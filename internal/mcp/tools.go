package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"shellyadmin/internal/core/compliance"
	"shellyadmin/internal/core/firmware"
	"shellyadmin/internal/db"
	"shellyadmin/internal/models"
	"shellyadmin/internal/services"
	"shellyadmin/internal/services/backup"
)

// register wires every read-only tool onto the given server. The audit
// helper logs each call (or error) through svc.LogCtx so MCP activity
// shows up in /api/logs filterable by request_id.
func register(server *mcp.Server, svc *services.AppService) {
	registerDeviceTools(server, svc)
	registerJobStatusTools(server, svc)
	registerTemplateTools(server, svc)
	registerCredentialTool(server, svc)
	registerSettingsTool(server, svc)
	registerLogsTool(server, svc)
	registerComplianceTool(server, svc)
	registerActionTools(server, svc)
}

// tool wraps a typed handler with the standard audit-logging boilerplate
// every read-only tool needs.
func tool[In, Out any](svc *services.AppService, name string, fn func(context.Context, In) (Out, error)) mcp.ToolHandlerFor[In, Out] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		out, err := fn(ctx, in)
		if err != nil {
			svc.LogCtx(ctx, "warn", fmt.Sprintf("mcp tool error: %s err=%v", name, err))
			var zero Out
			return nil, zero, err
		}
		svc.LogCtx(ctx, "info", fmt.Sprintf("mcp tool call: %s", name))
		return nil, out, nil
	}
}

// ----- list_devices / get_device / list_device_actions -----

type ListDevicesInput struct {
	Search string   `json:"search,omitempty" jsonschema:"substring matched against name, MAC, IP, app, or model (case-insensitive)"`
	Gen    int      `json:"gen,omitempty" jsonschema:"filter by device generation (2, 3, 4); 0 = all"`
	Limit  int      `json:"limit,omitempty" jsonschema:"max devices returned; 0 = unlimited"`
	Fields []string `json:"fields,omitempty" jsonschema:"return only these keys per device (e.g. [\"name\",\"ip\",\"fw\"]); mac is always included. Empty = the full shape (up to 59 keys, ~50 KB for a 44-device fleet), which exceeds typical MCP output caps. Unknown names are rejected with the list of valid ones."`
}

type ListDevicesOutput struct {
	// Devices is the slim DeviceListView shape (M8 — drops
	// supported_methods + batch + fw_id + consecutive_misses +
	// mqtt_flags_na), rendered as maps so the `fields` allowlist can drop
	// keys. Callers that need the dropped fields follow up with
	// get_device, which still returns the full Device.
	Devices []map[string]any `json:"devices"`
	Total   int              `json:"total"`
}

// projectViews renders the list views as maps, keeping only the requested
// keys. The full view declares 59 keys per device (fewer render when
// omitempty fields are unset), which is what makes an
// unfiltered fleet listing overflow MCP output caps — most callers want three
// or four of them. `mac` is always kept: a device list without its key is not
// useful, and a caller that forgot it would otherwise get rows it cannot act
// on. An unknown field name is an error rather than an empty column, so a typo
// surfaces at the call instead of looking like missing data.
func projectViews(views []models.DeviceListView, fields []string) ([]map[string]any, error) {
	raw, err := json.Marshal(views)
	if err != nil {
		return nil, err
	}
	var rows []map[string]any
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	for _, f := range fields {
		if f = strings.TrimSpace(f); f != "" {
			wanted[f] = true
		}
	}
	if len(wanted) == 0 {
		return rows, nil
	}
	wanted["mac"] = true
	if len(rows) > 0 {
		var unknown []string
		for f := range wanted {
			if _, ok := rows[0][f]; !ok {
				unknown = append(unknown, f)
			}
		}
		if len(unknown) > 0 {
			sort.Strings(unknown)
			valid := make([]string, 0, len(rows[0]))
			for k := range rows[0] {
				valid = append(valid, k)
			}
			sort.Strings(valid)
			return nil, fmt.Errorf("unknown field(s) %s; valid: %s",
				strings.Join(unknown, ", "), strings.Join(valid, ", "))
		}
	}
	for _, row := range rows {
		for k := range row {
			if !wanted[k] {
				delete(row, k)
			}
		}
	}
	return rows, nil
}

func filterDevices(in []models.Device, q ListDevicesInput) []models.Device {
	needle := strings.ToLower(strings.TrimSpace(q.Search))
	out := make([]models.Device, 0, len(in))
	for _, d := range in {
		if q.Gen != 0 && d.Gen != q.Gen {
			continue
		}
		if needle != "" {
			hay := strings.ToLower(d.Name + " " + d.MAC + " " + d.IP + " " + d.App + " " + d.Model)
			if !strings.Contains(hay, needle) {
				continue
			}
		}
		out = append(out, d)
		if q.Limit > 0 && len(out) >= q.Limit {
			break
		}
	}
	return out
}

type GetDeviceInput struct {
	Target string `json:"target" jsonschema:"MAC, IP, or device name"`
}

type ListDeviceActionsInput struct {
	Target string `json:"target" jsonschema:"MAC, IP, or device name"`
}

type ListDeviceActionsOutput struct {
	Actions []services.DeviceAction `json:"actions"`
}

func registerDeviceTools(server *mcp.Server, svc *services.AppService) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_devices",
		Description: "List Shelly devices known to ShellyAdmin. Optional search/gen/limit filters, and a `fields` allowlist to return only the columns you need — the unfiltered shape runs to 59 keys per device (~50 KB for 44 devices) and overflows MCP output caps.",
	}, tool(svc, "list_devices", func(_ context.Context, in ListDevicesInput) (ListDevicesOutput, error) {
		devices, err := svc.GetDevices()
		if err != nil {
			return ListDevicesOutput{}, err
		}
		filtered := filterDevices(devices, in)
		rows, perr := projectViews(models.ToListViews(filtered), in.Fields)
		if perr != nil {
			return ListDevicesOutput{}, perr
		}
		return ListDevicesOutput{Devices: rows, Total: len(filtered)}, nil
	}))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_device",
		Description: "Fetch full detail (config, status, capabilities, available actions) for a single device.",
	}, tool(svc, "get_device", func(_ context.Context, in GetDeviceInput) (services.DeviceDetail, error) {
		return svc.GetDeviceDetail(strings.TrimSpace(in.Target))
	}))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_device_actions",
		Description: "List the actions (reboot, factory_reset, ota_revert, switch toggles, etc.) supported by a specific device.",
	}, tool(svc, "list_device_actions", func(_ context.Context, in ListDeviceActionsInput) (ListDeviceActionsOutput, error) {
		actions, err := svc.ListDeviceActions(strings.TrimSpace(in.Target))
		if err != nil {
			return ListDeviceActionsOutput{}, err
		}
		return ListDeviceActionsOutput{Actions: actions}, nil
	}))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "export_device",
		Description: "Export a device's full state (device row + raw config + raw status + capabilities) as a single JSON document.",
	}, tool(svc, "export_device", func(_ context.Context, in GetDeviceInput) (services.DeviceExport, error) {
		return svc.ExportDevice(strings.TrimSpace(in.Target))
	}))
}

// ----- job status tools (no input) -----

type emptyInput struct{}

// ScanPendingItem is the slim per-device summary returned by scan_status.
// We deliberately do NOT echo the full models.Device shape that
// services.ScanStatus carries — for a typical fleet that's >60 KB and
// trips MCP client per-tool output caps. Keep this list to identifying
// fields; callers needing full detail should call get_device after
// confirming a discovery.
type ScanPendingItem struct {
	MAC   string `json:"mac"`
	IP    string `json:"ip"`
	Name  string `json:"name"`
	Model string `json:"model"`
	Gen   int    `json:"gen"`
	App   string `json:"app"`
	// IPChanged / PreviousIP: a known MAC now answers on another address.
	// confirm_scan would move the row, and its credentials, to IP.
	IPChanged  bool   `json:"ip_changed,omitempty"`
	PreviousIP string `json:"previous_ip,omitempty"`
}

type ScanStatusOutput struct {
	Running bool              `json:"running"`
	Found   int               `json:"found"`
	Total   int               `json:"total"`
	Done    int               `json:"done"`
	Pending []ScanPendingItem `json:"pending"`
	// Identifies which scan produced this result. Without it a client cannot
	// tell its own sweep from one the SPA started, and a stale pending list
	// is indistinguishable from a fresh one.
	JobID     int64  `json:"job_id"`
	StartedAt string `json:"started_at"`
}

// FirmwareStatusInput adds filter + paging knobs over services.FirmwareStatus
// so MCP clients can query slices of large fleets without tripping per-tool
// output caps. ADR-0011's "v0.2.x follow-ups" called this out for fleets
// past ~200 devices; the unfiltered call is still the default with all
// fields zero-valued.
type FirmwareStatusInput struct {
	Status    string `json:"status,omitempty" jsonschema:"filter by per-device status: 'ok', 'error', or 'na'"`
	HasUpdate bool   `json:"has_update,omitempty" jsonschema:"return only devices with an update available on either channel"`
	Search    string `json:"search,omitempty" jsonschema:"substring matched against MAC or IP (case-insensitive)"`
	Limit     int    `json:"limit,omitempty" jsonschema:"max device results returned; 0 = unlimited"`
	Offset    int    `json:"offset,omitempty" jsonschema:"skip this many post-filter results before returning"`
}

// FirmwareStatusOutput preserves the original Running/Done/Total job
// metrics for backward compatibility and adds FilteredTotal (post-filter,
// pre-page) and Returned (post-page) so paged clients can stitch results
// together.
type FirmwareStatusOutput struct {
	Running       bool              `json:"running"`
	Done          int               `json:"done"`
	Total         int               `json:"total"`
	FilteredTotal int               `json:"filtered_total"`
	Returned      int               `json:"returned"`
	Results       []firmware.Result `json:"results"`
}

func filterFirmwareResults(in []firmware.Result, q FirmwareStatusInput) []firmware.Result {
	wantStatus := strings.ToLower(strings.TrimSpace(q.Status))
	needle := strings.ToLower(strings.TrimSpace(q.Search))
	out := make([]firmware.Result, 0, len(in))
	for _, r := range in {
		if wantStatus != "" && strings.ToLower(r.Status) != wantStatus {
			continue
		}
		if q.HasUpdate && !r.StableUpdate && !r.BetaUpdate {
			continue
		}
		if needle != "" {
			hay := strings.ToLower(r.MAC + " " + r.IP)
			if !strings.Contains(hay, needle) {
				continue
			}
		}
		out = append(out, r)
	}
	return out
}

// pageFirmwareResults returns the [offset, offset+limit) slice plus the
// resulting length. Negative offset is treated as zero; offset past the
// end returns empty; limit==0 means "no cap".
func pageFirmwareResults(in []firmware.Result, limit, offset int) ([]firmware.Result, int) {
	if offset < 0 {
		offset = 0
	}
	if offset >= len(in) {
		return []firmware.Result{}, 0
	}
	tail := in[offset:]
	if limit > 0 && len(tail) > limit {
		tail = tail[:limit]
	}
	return tail, len(tail)
}

func slimScanPending(in []map[string]any) []ScanPendingItem {
	out := make([]ScanPendingItem, 0, len(in))
	for _, m := range in {
		// Round-trip through JSON so number/string coercion follows the
		// same rules as the SPA. Each map is a serialized models.Device.
		blob, err := json.Marshal(m)
		if err != nil {
			continue
		}
		var item ScanPendingItem
		if err := json.Unmarshal(blob, &item); err != nil {
			continue
		}
		out = append(out, item)
	}
	return out
}

func registerJobStatusTools(server *mcp.Server, svc *services.AppService) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "scan_status",
		Description: "Status of the current/last network scan job (running flag, progress, pending discoveries). Pending entries are slim summaries — call get_device for full state. job_id / started_at identify WHICH scan this describes: the SPA can start scans too, so a pending list may belong to someone else's sweep. When polling your own scan, check that job_id matches the one you saw after start_scan before trusting the result.",
	}, tool(svc, "scan_status", func(_ context.Context, _ emptyInput) (ScanStatusOutput, error) {
		raw, err := svc.ScanStatus()
		if err != nil {
			return ScanStatusOutput{}, err
		}
		return ScanStatusOutput{
			Running:   raw.Running,
			Found:     raw.Found,
			Total:     raw.Total,
			Done:      raw.Done,
			Pending:   slimScanPending(raw.Pending),
			JobID:     raw.JobID,
			StartedAt: raw.StartedAt,
		}, nil
	}))

	mcp.AddTool(server, &mcp.Tool{
		Name: "firmware_status",
		Description: "Status of the current/last firmware-check job (running flag, progress, per-device results). " +
			"Per-device results can be filtered (status, has_update, search) and paged (limit, offset) — useful past " +
			"~200 devices where the unfiltered payload approaches MCP per-tool output caps. Job-level fields (running, " +
			"done, total) are unchanged regardless of filter; filtered_total reports filter-only count, returned reports " +
			"the post-page slice length.",
	}, tool(svc, "firmware_status", func(_ context.Context, in FirmwareStatusInput) (FirmwareStatusOutput, error) {
		raw, err := svc.FirmwareStatus()
		if err != nil {
			return FirmwareStatusOutput{}, err
		}
		filtered := filterFirmwareResults(raw.Results, in)
		paged, returned := pageFirmwareResults(filtered, in.Limit, in.Offset)
		return FirmwareStatusOutput{
			Running:       raw.Running,
			Done:          raw.Done,
			Total:         raw.Total,
			FilteredTotal: len(filtered),
			Returned:      returned,
			Results:       paged,
		}, nil
	}))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "firmware_install_status",
		Description: "Status of the current/last firmware-install job (running flag, progress, per-device install outcomes).",
	}, tool(svc, "firmware_install_status", func(_ context.Context, _ emptyInput) (services.FirmwareInstallStatus, error) {
		return svc.FirmwareInstallStatus()
	}))
}

// ----- templates -----

type ListTemplatesOutput struct {
	Names []string `json:"names"`
}

type GetTemplateInput struct {
	Name string `json:"name" jsonschema:"template name as stored under /api/templates"`
}

func registerTemplateTools(server *mcp.Server, svc *services.AppService) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_templates",
		Description: "List provisioning template names.",
	}, tool(svc, "list_templates", func(_ context.Context, _ emptyInput) (ListTemplatesOutput, error) {
		names, err := svc.ListTemplates()
		if err != nil {
			return ListTemplatesOutput{}, err
		}
		return ListTemplatesOutput{Names: names}, nil
	}))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_template",
		Description: "Fetch a provisioning template by name (returns the JSON content and its credential reference, if any). Password, secret and HA1 values in the content are replaced by \"[redacted]\".",
	}, tool(svc, "get_template", func(_ context.Context, in GetTemplateInput) (services.TemplateRecord, error) {
		rec, err := svc.GetTemplate(strings.TrimSpace(in.Name))
		if err != nil {
			return rec, err
		}
		// Templates carry device admin, Wi-Fi and MQTT passwords in clear;
		// MCP must not hand them out (see redact.go).
		rec.Content = backup.RedactTemplateSecrets(rec.Content)
		return rec, nil
	}))
}

// ----- credentials (redacted) -----

type ListCredentialsOutput struct {
	Credentials []RedactedCredential `json:"credentials"`
}

func registerCredentialTool(server *mcp.Server, svc *services.AppService) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_credentials",
		Description: "List credential entries by name. Plaintext password and HA1 hashes are NEVER returned over MCP.",
	}, tool(svc, "list_credentials", func(_ context.Context, _ emptyInput) (ListCredentialsOutput, error) {
		creds, err := svc.ListCredentials()
		if err != nil {
			return ListCredentialsOutput{}, err
		}
		return ListCredentialsOutput{Credentials: redactCredentials(creds)}, nil
	}))
}

// ----- settings -----

// AppSettings carries one piece of secret material: MCPToken, decrypted by
// services.GetSettings. It is redacted to services.MCPTokenRedacted
// ("<set>") below, mirroring the HTTP API GET handler — the plaintext
// token must not leave the process over MCP either. If a future field
// stores a token or hash, add a redactor here before exposing it.
func registerSettingsTool(server *mcp.Server, svc *services.AppService) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_settings",
		Description: "Fetch the application settings (subnets, scan/refresh timeouts, compliance rules, firmware-check cadence, badge styling).",
	}, tool(svc, "get_settings", func(_ context.Context, _ emptyInput) (models.AppSettings, error) {
		settings, err := svc.GetSettings()
		if err != nil {
			return settings, err
		}
		if settings.MCPToken != "" {
			settings.MCPToken = services.MCPTokenRedacted
		}
		return settings, nil
	}))
}

// ----- logs -----

type GetLogsInput struct {
	Level  string `json:"level,omitempty" jsonschema:"filter by exact level: INFO, WARN, ERROR (case-insensitive)"`
	Search string `json:"search,omitempty" jsonschema:"substring match against the log message (case-insensitive)"`
	Risk   string `json:"risk,omitempty" jsonschema:"filter by risk level (e.g. low, medium, high) — only present on action audits since v0.1.10"`
	Limit  int    `json:"limit,omitempty" jsonschema:"cap the number of rows returned; 0 = unlimited"`
}

type GetLogsOutput struct {
	Logs  []db.LogEntry `json:"logs"`
	Total int           `json:"total"`
}

func registerLogsTool(server *mcp.Server, svc *services.AppService) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_logs",
		Description: "Fetch ShellyAdmin's audit log (the same rows the SPA's Logs page shows). Filterable by level, risk, and message substring.",
	}, tool(svc, "get_logs", func(_ context.Context, in GetLogsInput) (GetLogsOutput, error) {
		entries, err := svc.GetLogsFiltered(strings.TrimSpace(in.Level), strings.TrimSpace(in.Search), strings.TrimSpace(in.Risk))
		if err != nil {
			return GetLogsOutput{}, err
		}
		if in.Limit > 0 && len(entries) > in.Limit {
			entries = entries[:in.Limit]
		}
		return GetLogsOutput{Logs: entries, Total: len(entries)}, nil
	}))
}

// ----- compliance summary -----

type ComplianceSummaryOutput struct {
	TotalDevices        int            `json:"total_devices"`
	Compliant           int            `json:"compliant"`
	NonCompliant        int            `json:"non_compliant"`
	IssueCounts         map[string]int `json:"issue_counts"`
	NonCompliantDevices []DeviceIssue  `json:"non_compliant_devices"`
}

type DeviceIssue struct {
	MAC    string   `json:"mac"`
	Name   string   `json:"name"`
	IP     string   `json:"ip"`
	Issues []string `json:"issues"`
}

func registerComplianceTool(server *mcp.Server, svc *services.AppService) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "compliance_summary",
		Description: "Run the configured compliance rules across the fleet and report which devices fail and why.",
	}, tool(svc, "compliance_summary", func(_ context.Context, _ emptyInput) (ComplianceSummaryOutput, error) {
		settings, err := svc.GetSettings()
		if err != nil {
			return ComplianceSummaryOutput{}, err
		}
		devices, err := svc.GetDevices()
		if err != nil {
			return ComplianceSummaryOutput{}, err
		}
		out := ComplianceSummaryOutput{
			TotalDevices:        len(devices),
			IssueCounts:         map[string]int{},
			NonCompliantDevices: []DeviceIssue{},
		}
		for _, d := range devices {
			ok, issues := compliance.Evaluate(d, settings.Compliance)
			if ok {
				out.Compliant++
				continue
			}
			out.NonCompliant++
			for _, issue := range issues {
				out.IssueCounts[issue]++
			}
			out.NonCompliantDevices = append(out.NonCompliantDevices, DeviceIssue{
				MAC:    d.MAC,
				Name:   d.Name,
				IP:     d.IP,
				Issues: append([]string(nil), issues...),
			})
		}
		return out, nil
	}))
}
