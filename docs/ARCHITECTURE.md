# ShellyAdmin Architecture

See the agreed reference architecture in the external planning copy if needed, but this repository version is the source of truth for implementation.

Detailed accepted decisions are tracked in [adr/README.md](./adr/README.md).

## Summary

ShellyAdmin is a single-container, LAN-only, single-user operations console for Shelly devices.

Core principles:

- SQLite-backed
- staged discovery
- current observed state only
- manual, previewed operations
- guided provisioning first
- advanced provisioning available via JSON mode
- audit logs as the operator-facing log surface
- advisory compliance model
- manual-first risky operations

## Decision Baseline

The accepted decision set (ADR-0001 onward) is listed, with status, in the
[ADR index](./adr/README.md). It is not repeated here — the copy that used to
be here had stopped at ADR-0010.

## Layers

- `internal/api`: HTTP endpoints and session handling
- `internal/services`: workflows and job orchestration, split by topic:
  - `app.go` — service struct, lifecycle, settings, templates, logs, shared helpers
  - `app_jobs.go` — refresh / scan / firmware-check / firmware-install job orchestration and lifecycle
  - `app_clients.go` — per-device option builders (scanner / setter / firmware / provisioner) and the cross-cutting `refreshFirmwareCache` helper
  - `app_backup.go` — backup export/import and dry-run impact reporting
  - `app_credentials.go` — credential and credential-group CRUD
- `internal/core`: Shelly protocol logic — `scanner`, `firmware`, `setters`, `provisioner`, `compliance`, `shellyclient`, `secretbox`, plus the small `clock` package that abstracts wall time so the protocol packages can be tested deterministically without mocking the time package globally. `internal/core/firmware/autoupdate.go` reads/writes the per-device auto-update mode by manipulating `Schedule.*` jobs (Shelly Gen2+ has no dedicated OTA-config method)
- `internal/mcp`: optional Model Context Protocol server (added v0.1.19, opt-in). Exposes 21 tools as thin adapters over `services.AppService` (the HTTP listener runs on the same process-wide instance as the API since v1.4.0 — `mcp.BuildWithService`) over two transports: an HTTP listener on `:8081` (started when a token is resolved — from `SHELLYADMIN_MCP_TOKEN`, or from the persisted settings since v0.1.20 — and off by default; bearer-token gated), and `shellyctl mcp` over stdio for a client on the same host (v0.2.3). **13 of the tools are read-only and 8 change device state** — the latter are confirm-gated: without `confirm: true` they return a preview and do not call the underlying method (v0.1.22). Nothing in the surface mutates ShellyAdmin's own config. Design rationale, and the addenda that added the state-changing tools and the stdio transport, in [adr/0011-mcp-read-only-server.md](./adr/0011-mcp-read-only-server.md); the agent threat model in [adr/0014-mcp-agent-threat-model.md](./adr/0014-mcp-agent-threat-model.md).
- `internal/db`: persistence and migrations
- `web`: embedded Svelte UI

### Testability seams (M3, v0.1.15)

Each device-talking package exposes its public entry point in two layers:

- `…WithOptions(ctx, …, opts Options)` — production callers. Builds a `*shellyclient.Client` from `Options`, then delegates.
- `…OnClient(ctx, client, …)` — accepts a pre-built `shellyclient.Client` directly. Tests construct an `httptest.NewServer` fake-Shelly + a client aimed at it.

`scanner.ProbeOptions` and `firmware.Options` carry an optional `Clock clock.Clock` field — nil falls back to `clock.Real()`. Tests inject `clock.NewFake(t)` + `Advance(d)` to pin timestamp-bearing fields to deterministic values. Production behaviour is unchanged from before the seam was added.

## Data Model

Primary tables:

- `devices`
- `settings`
- `templates`
- `credentials`
- `credential_groups`
- `device_credential_groups`
- `jobs`
- `audit_log`

No historical device-state timeline is required.

Current device-state nuance:

- `last_seen` represents the last successful device retrieval
- the latest refresh attempt status is tracked separately so the UI can mark a device as stale even when an older successful snapshot exists

## Job Policy

Auto-restart after container restart:

- scan
- refresh
- firmware check (re-issues `Shelly.CheckForUpdate` + `Schedule.List` per device)

Do not auto-restart:

- firmware install (`firmware_install` job — bulk `Shelly.Update` + per-device version polling)
- provision

## Provisioning

Two modes:

1. Guided mode
2. Advanced mode

Current implementation exposes both modes directly in the Provision view.

Provisioning safety constraints:

- targets must be valid IP addresses
- only local/private/link-local targets are allowed
- loopback/unspecified/multicast targets are blocked

## Logging

- audit events in SQLite
- UI exposes audit logs only

## Runtime Concurrency

- scan and refresh jobs run through bounded worker pools
- configured concurrency limits active network probes and prevents unbounded goroutine fan-out
- `AppService` owns a root context; on shutdown (SIGTERM) it is cancelled, in-flight jobs observe the cancellation, and their job rows are marked `interrupted` immediately rather than waiting for the stale-job guard

## API Versioning Policy

From v1.0.0 the HTTP API surface carries a stability guarantee. It is
documented under the `info.version: "v1"` field in the OpenAPI spec
served at `/api/openapi/v1.json`; that field names the contract
generation, not a URL prefix. (Before v1.0.0 the 0.x lines shipped
without any such guarantee — breaking changes between minor releases
were explicitly reserved.)

The policy in force:

- **`/api/*`** stays stable — the unversioned prefix *is* generation 1
  of the contract, per [ADR-0018](./adr/0018-api-surface-versioning.md).
  Routes can gain new optional query parameters and new optional
  response fields; existing required fields cannot rename or change
  shape.
- **Breaking changes** ship behind a new `/api/v2/` prefix. The
  generation-1 routes continue to work for one full release cycle,
  marked with a `Deprecation: true` response header so client tooling
  (the SPA, MCP clients, ad-hoc scripts) can warn before the
  removal window closes.
- **Removal**: an `/api/*` route may be deleted at the v3 cut,
  not before. Operators get two release lines to migrate their
  external scripts.

The OpenAPI document's `paths` keyspace is the contract surface.
Adding a new route is non-breaking. Renaming a request/response
field is breaking. Adding a new required field is breaking. Adding
a new optional field is non-breaking. The `cmd/modelschema` drift
check (Phase 3 / M3) catches accidental Go-struct changes that
would tilt the wire shape.

This policy is the T7 from the consolidated review's Phase 4
shortlist. It was resolved in [ADR-0018](./adr/0018-api-surface-versioning.md):
no `/api/v1/*` prefix is mounted — the unversioned surface is
generation 1, and the `Deprecation` header attaches to it when a
`/api/v2/*` generation first ships. Until then the policy is codified
here so the next person to ship a breaking change has a written rule to
follow.

## Deployment

Primary target:

- one Docker container

Current distribution assumption:

- GitHub tagged source releases are the canonical release artifact
- container builds are expected to be reproducible directly from the tagged repository checkout
- GHCR-published images are the canonical container artifact for release consumption

Optional:

- reverse proxy with TLS termination

## UI Notes (Current)

- Devices is the primary operational surface:
  - sortable table
  - configurable columns
  - auto refresh
  - configurable refresh timeout
  - per-row refresh/delete actions
  - stale/fresh signal based on latest refresh outcome
- Time presentation follows ADR-0007:
  - locale-aware display in Devices
  - the per-device detail page reuses the same `Last Success` formatting policy
- Per-device compliance details are shown via the compliance badge hover in Devices.
- Per-device detail is the secondary operational surface:
  - status summary
  - capabilities
  - safe single-device actions
  - raw config/status snapshots for troubleshooting
- Provision, Auth Groups, and Compliance follow a shared two-column layout:
  - left: settings/rules/groups
  - right: device list
- Template management lives entirely on the Provision page (see ADR-0008):
  - load, edit, save, delete, and rename templates in-context
  - Settings no longer exposes a Templates section
- Provision and Compliance share a common section and field ordering policy (see ADR-0008):
  - section order: sys → mqtt → cloud → ws → ble → wifi → auto_update → matter → modbus → zigbee
  - sys field order: name (provision only) → tz → sntp → debug_ws → debug_udp → rpc_udp → lat → lon → eco → discoverable
  - the legacy `ota` section is no longer rendered; auto-update lives under its own `auto_update` section, implemented via `Schedule.*` rather than a (non-existent) `OTA.SetConfig` method
- Firmware page shares the Stable/Beta channel selector with the Devices page via a localStorage-backed Svelte store (`firmwareChannel`). Toggling on either page propagates immediately.
- Generation badge colors (Gen 2 / 3 / 4) are operator-configurable via Settings → UI Preferences and shared between the Devices and Firmware pages.

## Implementation notes (moved from CLAUDE.md, 2026-12-18)

### MCP server (HTTP + stdio, opt-in)

Lives in `internal/mcp/`. Two transports share the same 21-tool surface:

- **HTTP** (default for remote access): `cmd/shellyctl/main.go` starts a second listener on `:8081` (configurable via `SHELLYADMIN_MCP_PORT` / `SHELLYADMIN_MCP_BIND`) that speaks Streamable HTTP MCP. Token comes from one of two sources, resolved in this order: (1) `SHELLYADMIN_MCP_TOKEN` env var (operator override, always wins; via `services.DecodeSecretValue` so `_FILE` indirection works), (2) `AppSettings.MCPEnabled && AppSettings.MCPToken != ""` from the persisted settings (added in v0.1.20). When neither is set, the listener does not bind. Authenticated by the resolved token via either `Authorization: Bearer <token>` header **or** a URL whose first path segment IS the token (e.g. `http://host:8081/<token>/` — same shape Home Assistant uses, ergonomic for `mcp-remote`-style clients). Both checks run through `subtle.ConstantTimeCompare`; the matched path prefix is stripped before reaching the SDK handler. The handler runs **stateless** (`StreamableHTTPOptions{Stateless: true}`, v1.5.1): no `Mcp-Session-Id` is issued or checked, every POST gets a temporary session, GET/DELETE answer 405. Reason: in session mode the id lives only in memory, so every container recreate left connected clients on a 404 they never recovered from. This only holds while no tool makes a server→client request (sampling, elicitation, roots) — the SDK rejects those in stateless mode, so adding one means revisiting this choice. Price: a connected client sees added or changed tools only after it reconnects. Guarded by `TestHTTPSurvivesUnknownSessionID`. Stdio is unaffected.
- **Stdio** (v0.2.3+, for Claude Desktop on the same host): `shellyctl mcp` subcommand. `cmd/shellyctl/mcp_stdio.go` opens the database, builds a minimal AppService (no background workers — query session, not server), and serves over `mcp.StdioTransport` via `internal/mcp.RunStdio`. No transport-level auth — the parent process spawning the binary IS the trust boundary; host filesystem permissions on the data dir are the remaining gate. Logs to stderr; stdout carries JSON-RPC frames. SQLite WAL mode handles concurrent readers if a long-running HTTP-mode container shares the same data dir.

- **Surface (v0.2.3)**: 21 tools. **13 read-only**: list_devices, get_device, list_device_actions, scan_status, firmware_status, firmware_install_status, list_templates, get_template, list_credentials, get_settings, get_logs, export_device, compliance_summary. **8 state-changing, all confirm-gated**: refresh_device, refresh_all_devices, start_scan, confirm_scan, firmware_check, firmware_install, execute_device_action, bulk_action. All thin adapters over `services.AppService`. Hard exclusion: anything that mutates ShellyAdmin's *own* config (save_settings, save_credential, save_template, provision, clear_logs).
- **`list_devices` field projection (v1.1.0).** The DeviceListView declares 59 keys per device, so
  an unfiltered fleet listing rendered ~50 KB at 44 devices — the client refused it and spilled to a
  temp file, and consumers went back to `jq` over a dump instead of calling the tool. A `limit` input
  existed but the payload was oversized before it could help. Fixed with a `fields:` allowlist
  (`projectViews` in `internal/mcp/tools.go`) rather than `offset`, because most callers want three
  or four columns, not the first N rows: measured 49,765 B → 4,709 B for the same 44 devices at
  four requested fields. `mac` is always kept — a row without its key cannot be acted on — and an
  unknown field name is an error listing the valid ones, so a typo surfaces at the call instead of
  looking like missing data.
- **`firmware_status` paging (v0.2.3)**: optional `status` / `has_update` / `search` / `limit` / `offset` inputs; output adds `filtered_total` (post-filter) and `returned` (post-page) alongside the unchanged `running` / `done` / `total` job-level metrics. Matters past ~200 devices where the unfiltered payload approaches MCP per-tool output caps.
- **Confirm-flow contract** (added v0.1.22, see `internal/mcp/tools_actions.go` `confirmPolicy`): every state-changing tool has a `Confirm bool` input. Without `confirm: true` the tool returns a typed preview (`SimpleActionResult.Preview=true` + per-tool fields like target counts, risk levels, per-target eligibility from `PreviewBulkAction`) and does NOT call the underlying AppService method. With `confirm: true` it executes. Each call audit-logs `mode=preview` or `mode=confirmed` so operators can pair them by request_id. `actionTool` wraps the context with `services.WithRisk(ctx, "low|medium|high")` so audit rows carry `risk_level`. The tool description includes a verbatim "OPERATOR APPROVAL REQUIRED" policy paragraph telling the LLM to summarize and ask before passing confirm=true.
- **Secret hygiene**: `list_credentials` and `get_settings` route through `internal/mcp/redact.go`; `get_template` runs the content through `backup.RedactTemplateSecrets` (v1.4.0 — templates carry `auth.pass`, Wi-Fi PSKs and the MQTT password in clear, and the tool used to return them). Plaintext password and HA1 hashes never leave the process via MCP. New fields with secret material must add a redactor before they're exposed.
- **Audit**: every tool call logs through `service.LogCtx(ctx, ...)`; `X-Request-ID` is honored on the request and echoed back. Audit rows show in `/api/logs` with `mcp ` prefix, filterable by request_id.
- **Why a separate port** (not `/mcp` on `:8080`): the MCP auth path stays off the cookie + CSRF middleware chain that protects the SPA, and an MCP listener bind failure is isolated from the main UI.
- **`scan_status` carries `job_id` / `started_at` (v1.2.0)** so a caller can tell its own sweep from one the SPA started. Scans have two triggers and no scheduler, and `running: false` is equally true of your finished scan and of a foreign one whose row has not flipped — see the measurement-protocol note further down. Pass-through from the job row, no new state. A new tool that reports on a job should carry the same two fields rather than leaving the caller to guess whose job it is.
- **`scan_status` returns slim pending entries** (`{mac, ip, name, model, gen, app}` only, not full `models.Device`) — full payload was ~63 KB on a 44-device fleet and tripped MCP client output caps. The SPA shape is unchanged. If you add another tool that returns lists keyed off `models.Device`, follow the same pattern (`internal/mcp/tools.go` `slimScanPending` / `ScanPendingItem`).
- **Target resolution** for `get_device` / `list_device_actions` / `export_device` accepts MAC, IP, **or device name** (`services.GetDeviceDetail`). Don't reintroduce a MAC/IP-only check there — the tool descriptions advertise all three. **`execute_device_action` is stricter (v1.4.0):** device names come from the devices themselves, so `resolveUniqueDevice` (`internal/mcp/tools_actions.go`) refuses an IP or name that matches more than one row, and the confirmed call executes against the MAC resolved in that call rather than re-resolving the raw target. The single `confirm` flag stays — ADR-0011's 2026-11-29 addendum records why a preview token would not close the prompt-injection gap.
- **MCP token in settings is encrypted at rest** via `internal/core/secretbox`. `services.SaveSettings` seals; `services.GetSettings` opens. The API GET handler in `internal/api/handler.go` re-redacts to `services.MCPTokenRedacted` (`"<set>"`) before sending to the SPA. When the SPA round-trips settings unchanged, sending `"<set>"` back means "keep the existing token" (the magic value to preserve, not a literal token). Don't expose plaintext `MCPToken` over any new API surface — add a redactor first.
- **MCP listener lifecycle is live** as of v0.1.21. `services.AppService` owns an `*MCPController` (`internal/services/app_mcp.go`) holding the `*http.Server`. `SaveSettings` calls `ReconcileMCPFromSettings` after persisting, which serializes start/stop/rotate transitions on a controller-local mutex. Env-locked instances ignore reconcile. `cmd/shellyctl/main.go` injects a builder closure via `SetMCPParams` (avoids a services↔mcp import cycle) that calls `mcp.BuildWithService(service, …)` with the shared service. `Stop(ctx)` tears the listener down before draining background workers. **One AppService is shared between main.go, the API handlers and the MCP listener** — `api.Config.Service` for the handlers, `BuildWithService` for MCP. 🩸 Until v1.4.0 main.go passed `mcp.Build`, which calls `services.NewAppService` again: the MCP surface ran on a second instance with its own provision/firmware reservation maps and lifecycle ctx, so an MCP `firmware_install` ignored a provision running from the SPA on the same device, and MCP jobs escaped `Stop()` — while the comment two lines above claimed a single shared service. `mcp.Build` (fresh service) remains only for tests and standalone use; don't wire it into main.go again.
- **`api.Config.Service`** is the way the api package consumes the shared AppService. When set, NewHandler reuses it; when nil, NewHandler still falls back to constructing its own (kept for tests that don't need to share state). main.go always sets it.

See [docs/adr/0011-mcp-read-only-server.md](./adr/0011-mcp-read-only-server.md) for the full design rationale, the v0.1.22 state-changing tools addendum, and the v0.2.3 stdio + paging follow-up.

### Key Files

| File                                       | Role                                                                          |
| ------------------------------------------ | ----------------------------------------------------------------------------- |
| `internal/services/app.go`                 | Service layer; job scheduling, refresh/scan orchestration                     |
| `internal/services/device_surface.go`      | Bulk actions (set_sntp_server, reboot, etc.)                                  |
| `internal/core/scanner/scanner.go`         | Device discovery & probing; populates `models.Device`                         |
| `internal/core/firmware/firmware.go`       | `Shelly.GetDeviceInfo` + `Shelly.CheckForUpdate` per channel; install trigger |
| `internal/core/firmware/autoupdate.go`     | `Schedule.*`-based auto-update read/write (see ADR-0009)                      |
| `internal/core/firmware/methods.go`        | `Shelly.ListMethods` capability probe (see ADR-0010)                          |
| `internal/core/provisioner/provisioner.go` | Template-based fleet provisioning                                             |
| `internal/core/compliance/compliance.go`   | Compliance rule evaluation                                                    |
| `internal/core/setters/setters.go`         | Targeted single-field setters for bulk actions                                |
| `internal/core/clock/clock.go`             | Tiny `Clock` interface + `Real()` + `Fake.Advance(d)` for deterministic tests |
| `internal/core/secretbox/secretbox.go`     | NaCl secretbox envelope encryption for credential at-rest storage             |
| `internal/core/shellyclient/client.go`     | Device HTTP client: Digest auth, 4 MiB response cap, `ExpectedMAC` identity check before any credential is sent |
| `internal/db/rotate_snapshots.go`          | `RotateSnapshots` — re-seals the auto-backup snapshots during `rotate-key`   |
| `internal/middleware/requestid.go`         | `X-Request-ID` middleware; IDs propagate to audit_log rows and slog attrs     |
| `internal/services/password.go`            | Argon2id hash/verify for `SHELLYADMIN_PASS_HASH`                              |
| `internal/services/store.go`               | `Store` interface at the service/DB boundary                                  |
| `internal/api/errors.go`                   | `respondError` / `respondUserError` — sanitized HTTP error responses          |
| `internal/models/device.go`                | Device struct (source of truth for all device fields)                         |
| `internal/models/settings.go`              | ComplianceRules, AppSettings, etc.                                            |
| `internal/mcp/server.go`                   | `Build` — HTTP MCP listener (token-gated, request-id middleware)              |
| `internal/mcp/stdio.go`                    | `RunStdio` — same tool surface over `mcp.StdioTransport` (v0.2.3+)            |
| `internal/mcp/tools.go`                    | Read-only tools + filter/page helpers (firmware_status, list_devices, etc.)   |
| `internal/mcp/tools_actions.go`            | Confirm-gated state-changing tools + `actionTool` audit wrapper (v0.1.22+)    |
| `cmd/shellyctl/mcp_stdio.go`               | `shellyctl mcp` subcommand entry — minimal AppService, stderr-only logs      |
| `web/src/pages/Provision.svelte`           | Provisioning UI — form editor + JSON editor                                   |
| `web/src/pages/provision/`                 | Section forms: Sys, Mqtt, Ws, Ble, Wifi, Eth, Modbus, Zigbee, Scripts, Webhooks (v0.2.4), Cover (v0.2.5), ZigbeeOps (v0.2.6), UserCA |
| `web/src/pages/Compliance.svelte`          | Compliance rules UI                                                           |

---

### Provisioner Template Sections

Sections in a template JSON map to backend handlers in `applySection()`:

| Section key   | Handler                                                                                  |
| ------------- | ---------------------------------------------------------------------------------------- |
| `sys`         | `Sys.SetConfig`                                                                          |
| `mqtt`        | `MQTT.SetConfig`                                                                         |
| `ws`          | `WS.SetConfig`                                                                           |
| `ble`         | `BLE.SetConfig`                                                                          |
| `cloud`       | `Cloud.SetConfig`                                                                        |
| `matter`      | `Matter.SetConfig`                                                                       |
| `wifi`        | `Wifi.SetConfig` (full surface: sta, sta1, roam, static IPv4)                            |
| `auth`        | `Shelly.SetAuth`                                                                         |
| `ota`         | catch-all handler; Shelly returns 404 → `skipped` (form + normalizer removed in v0.0.16) |
| `kvs`         | `KVS.Set` per key                                                                        |
| `script`      | `Script.SetConfig` per id (loop like kvs)                                                |
| `ui`          | `UI.SetConfig`                                                                           |
| `gen2_rpc`    | arbitrary method map                                                                     |
| `gen1_http`   | skipped (legacy; Gen1 no longer supported)                                               |
| anything else | `<Capitalized>.SetConfig`                                                                |

Template variable substitution: `{device_name}` is replaced with the device's configured name (from `Shelly.GetConfig` → `sys.device.name`).

---

### Job Locking

Long-running jobs (refresh, scan, firmware_check) use a SQLite-backed status:

- `"running"` — job active
- `"done"` / `"failed"` — terminal
- `"interrupted"` — set on startup for any jobs stuck in `"running"` from a previous crash

A **stale-job guard** (2-minute timeout) prevents stuck `"running"` jobs from blocking manual triggers. Refresh jobs are **not** auto-restarted on startup (unlike scan/firmware_check) because they are user-initiated.

---

### Compliance Rules

Compliance rules in `models.ComplianceRules` are evaluated in `compliance.Evaluate()`. Key behaviors:

- `cloud_enabled` checks the device's cloud enable setting (distinct from `cloud_connected`)
- Custom rules support `source: device | config | status`, path traversal with `.`, operators: `eq` (default), `ne`, `contains`, `regex`, `exists`
- `{device_name}` token in rule values is substituted with the device's effective name

---

### Testability Pattern: OnClient Seams + Clock

Added in v0.1.15 (M3a). Each device-talking package (`internal/core/{scanner,firmware,setters}`) ships in two layers:

- **Public `…WithOptions` / `New(opts)` entry points** — production callers use these. They build a `*shellyclient.Client` from `Options` and delegate to the seam below. Behavior unchanged from before M3.
- **`…OnClient` seams** — accept a pre-built `*shellyclient.Client` directly. The precedent is `firmware/methods.go:30 ListSupportedMethodsOnClient`; v0.1.15 brought scanner / firmware / setters into line. Tests construct a `httptest.NewServer` fake-Shelly + a `shellyclient.Client` aimed at it, then call the OnClient variant.

`scanner.ProbeOptions` and `firmware.Options` carry an optional `Clock clock.Clock` field — nil falls back to `clock.Real()`. Tests inject `clock.NewFake(t)` + `Advance(d)` to pin timestamp-bearing fields (`LastSeen`, `AuthLockedUntil`, `CheckedAt`) to deterministic values.

When you add a new device-talking call site, follow the same pattern:

1. Public `…WithOptions` builds the client from `Options`.
2. Internal `…OnClient(ctx, client, …)` does the work.
3. Any wall-clock dependency goes through `clk.Now()`, not `time.Now()`.

The shared test fixture for firmware lives at `internal/core/firmware/helpers_test.go` (`fakeShelly` — per-method handler map, call recorder, defaults to the Shelly non-standard 404 RPC error for unregistered methods). Reuse it for new firmware tests.

---

### App Settings (operator-facing)

Defined in `models.AppSettings` (`internal/models/settings.go`), normalised on load via `Normalize()`. Notable knobs:

| Field                         | JSON key                         | Default     | Bounds      | Notes                                                                                         |
| ----------------------------- | -------------------------------- | ----------- | ----------- | --------------------------------------------------------------------------------------------- |
| `FirmwareInstallTimeout`      | `firmware_install_timeout`       | 600 (10 min) | `> 0`, and `≥ quiet + 150` | Per-device cap before install_job marks "unknown". Normalize forces the floor so the timeout can't expire before the first poll |
| `FirmwareInstallQuietPeriod`  | `firmware_install_quiet_period`  | 150         | `(0, 600]` s; 0 = unset → default | How long install_job leaves the device alone after the trigger. Hygiene, **not** a fix — see the OTA-failure section above (v0.5.6 claimed otherwise, v0.5.7 retracted) |
| `FirmwareInstallPollInterval` | `firmware_install_poll_interval` | 5           | `[1, 60]` s | How often the install_job re-queries device firmware **after** the quiet period (added v0.1.13)                                               |
| `FirmwareCheckInterval`       | `firmware_check_interval`        | 0 (off)     | `≥ 0` s     | Periodic firmware_check job cadence; 0 disables the scheduler                                 |

The pattern for adding a new knob:

1. Field on `AppSettings` with JSON tag.
2. Default in `DefaultSettings()`.
3. Bounds clamp in `Normalize()`.
4. A `…FromSettings(s) <Type>` helper in the consuming service (see `firmwareInstallTimeoutFromSettings` / `firmwareInstallPollIntervalFromSettings` in `internal/services/app_jobs.go`).
5. Settings.svelte input — match `firmware_install_timeout`'s number-input shape unless a preset dropdown fits better.
6. TS field on `AppSettings` in `web/src/lib/types.ts`.
