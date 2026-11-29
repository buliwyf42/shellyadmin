package api

import (
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"

	"shellyadmin/internal/middleware"
	"shellyadmin/internal/models"
	"shellyadmin/internal/services"
)

// GetSettings returns the persisted AppSettings with MCPToken redacted
// to MCPTokenRedacted ("<set>") when non-empty. The SPA round-trips that
// placeholder on save; SaveSettings interprets it as "keep existing
// token unchanged."
func (h *Handler) GetSettings(c *gin.Context) {
	settings, err := h.service.GetSettings()
	if err != nil {
		h.respondError(c, http.StatusInternalServerError, "internal error", err)
		return
	}
	if settings.MCPToken != "" {
		settings.MCPToken = services.MCPTokenRedacted
	}
	// Runtime overlays for the UI: env-managed state + live listener
	// status. Neither is persisted.
	settings.MCPManagedByEnv = h.service.MCPManagedByEnv()
	settings.MCPRunning = h.service.MCPRunning()
	c.JSON(http.StatusOK, settings)
}

// SaveSettings persists the operator-supplied AppSettings. The
// service-layer Normalize() clamps numeric ranges; ValidateSettings
// rejects invalid MCP token formats and compliance regexes before
// the row is written.
func (h *Handler) SaveSettings(c *gin.Context) {
	var settings models.AppSettings
	if err := decodeJSON(c, &settings, 64*1024); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid settings"})
		return
	}
	if middleware.AuthMethod(c) == middleware.AuthMethodPAT && !slices.Contains(middleware.PATScopes(c), middleware.ScopeAdmin) {
		current, err := h.service.GetSettings()
		if err != nil {
			h.respondError(c, http.StatusInternalServerError, "internal error", err)
			return
		}
		if changed := adminOnlySettingsChanged(current, settings); len(changed) > 0 {
			c.JSON(http.StatusForbidden, gin.H{
				"error":          "changing these settings requires the admin scope",
				"required_scope": middleware.ScopeAdmin,
				"fields":         changed,
			})
			return
		}
	}
	if err := h.service.SaveSettings(settings); err != nil {
		h.respondUserError(c, http.StatusBadRequest, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// adminOnlySettingsChanged lists the settings a non-admin PAT may not change,
// because each grants more than settings:write: the MCP token unlocks every
// device and firmware tool, and the audit fields control where the admin-only
// audit log goes and how long it is kept. Cookie sessions and admin PATs are
// not checked. Values are compared after Normalize, and the "<set>"
// placeholder counts as "token unchanged", so a GET → edit → POST round-trip
// of other fields still works.
func adminOnlySettingsChanged(current, incoming models.AppSettings) []string {
	incoming.Normalize()
	var changed []string
	if incoming.MCPEnabled != current.MCPEnabled {
		changed = append(changed, "mcp_enabled")
	}
	if incoming.MCPToken != services.MCPTokenRedacted && incoming.MCPToken != current.MCPToken {
		changed = append(changed, "mcp_token")
	}
	if incoming.AuditWebhookURL != current.AuditWebhookURL {
		changed = append(changed, "audit_webhook_url")
	}
	if incoming.AuditWebhookMinLevel != current.AuditWebhookMinLevel {
		changed = append(changed, "audit_webhook_min_level")
	}
	if incoming.AuditRetentionDays != current.AuditRetentionDays {
		changed = append(changed, "audit_retention_days")
	}
	return changed
}
