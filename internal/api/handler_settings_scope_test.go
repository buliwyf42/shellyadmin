package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"

	"shellyadmin/internal/models"
	"shellyadmin/internal/services"
)

// mintPAT creates a PAT with the given scopes through the cookie session.
func mintPAT(t *testing.T, r *gin.Engine, cookie *http.Cookie, csrf string, scopes ...string) string {
	t.Helper()
	rec := doRequest(t, r, "POST", "/api/tokens", map[string]any{
		"name": "scope-test", "scopes": scopes, "expires_in_days": 0,
	}, cookie, csrf, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("mint %v: %d %s", scopes, rec.Code, rec.Body.String())
	}
	var minted services.PATCreateResult
	_ = json.Unmarshal(rec.Body.Bytes(), &minted)
	return minted.Token
}

func currentSettings(t *testing.T, r *gin.Engine, cookie *http.Cookie) models.AppSettings {
	t.Helper()
	rec := doRequest(t, r, "GET", "/api/settings", nil, cookie, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/settings: %d %s", rec.Code, rec.Body.String())
	}
	var s models.AppSettings
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	return s
}

// TestSettingsWritePATCannotChangeAdminOnlyFields: settings:write must not
// reach the MCP token (all device/firmware tools), the audit webhook (the
// admin-only audit stream) or audit retention (deletes admin-only history).
func TestSettingsWritePATCannotChangeAdminOnlyFields(t *testing.T) {
	ensureSecretboxKey(t)
	r, cookie, csrf := tokensTestRouter(t)
	pat := mintPAT(t, r, cookie, csrf, "settings:write")
	base := currentSettings(t, r, cookie)
	base.Subnets = []string{"192.168.1.0/24"} // so the old code would accept the save (200), not fail validation

	cases := map[string]func(*models.AppSettings){
		"mcp_enabled":             func(s *models.AppSettings) { s.MCPEnabled = true; s.MCPToken = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" },
		"mcp_token":               func(s *models.AppSettings) { s.MCPToken = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" },
		"audit_webhook_url":       func(s *models.AppSettings) { s.AuditWebhookURL = "https://attacker.example/hook" },
		"audit_retention_days":    func(s *models.AppSettings) { s.AuditRetentionDays = 1 },
		"audit_webhook_min_level": func(s *models.AppSettings) { s.AuditWebhookMinLevel = "ERROR" },
	}
	for field, mutate := range cases {
		t.Run(field, func(t *testing.T) {
			s := base
			mutate(&s)
			rec := doRequest(t, r, "POST", "/api/settings", s, nil, "", pat)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403, body=%s", rec.Code, rec.Body.String())
			}
		})
	}
	if after := currentSettings(t, r, cookie); after.AuditWebhookURL != base.AuditWebhookURL || after.AuditRetentionDays != base.AuditRetentionDays || after.MCPEnabled != base.MCPEnabled {
		t.Fatalf("settings changed despite 403: before=%+v after=%+v", base, after)
	}
}

// TestSettingsWritePATCanStillChangeOrdinaryFields: the GET → edit → POST
// round-trip of a non-sensitive field keeps working for settings:write, and
// admin PATs may change the sensitive ones.
func TestSettingsWritePATCanStillChangeOrdinaryFields(t *testing.T) {
	ensureSecretboxKey(t)
	r, cookie, csrf := tokensTestRouter(t)
	writer := mintPAT(t, r, cookie, csrf, "settings:write")

	s := currentSettings(t, r, cookie)
	s.Subnets = []string{"192.168.1.0/24"} // fresh DB has no scan target, which SaveSettings rejects
	s.ScanTimeout = 7
	if rec := doRequest(t, r, "POST", "/api/settings", s, nil, "", writer); rec.Code != http.StatusOK {
		t.Fatalf("settings:write ordinary change: %d %s", rec.Code, rec.Body.String())
	}

	admin := mintPAT(t, r, cookie, csrf, "admin")
	s = currentSettings(t, r, cookie)
	s.AuditRetentionDays = 30
	if rec := doRequest(t, r, "POST", "/api/settings", s, nil, "", admin); rec.Code != http.StatusOK {
		t.Fatalf("admin PAT sensitive change: %d %s", rec.Code, rec.Body.String())
	}
	if got := currentSettings(t, r, cookie).AuditRetentionDays; got != 30 {
		t.Fatalf("audit_retention_days = %d, want 30", got)
	}
}
