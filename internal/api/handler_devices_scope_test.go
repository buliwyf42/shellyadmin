package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"

	"shellyadmin/internal/services"
)

// mintScopedPAT creates a PAT with the given scopes through the cookie session.
func mintScopedPAT(t *testing.T, r *gin.Engine, cookie *http.Cookie, csrf string, scopes ...string) string {
	t.Helper()
	rec := doRequest(t, r, "POST", "/api/tokens", map[string]any{
		"name": "devices-scope-test", "scopes": scopes, "expires_in_days": 0,
	}, cookie, csrf, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("mint %v: %d %s", scopes, rec.Code, rec.Body.String())
	}
	var minted services.PATCreateResult
	_ = json.Unmarshal(rec.Body.Bytes(), &minted)
	return minted.Token
}

// TestDevicesWritePATCannotRunFirmwareActions: firmware_update, ota_revert and
// bulk set_auto_update do what POST /api/firmware/update does, so a PAT with
// only devices:write must get 403 for them, as it does on the firmware route.
func TestDevicesWritePATCannotRunFirmwareActions(t *testing.T) {
	r, cookie, csrf := tokensTestRouter(t)
	pat := mintScopedPAT(t, r, cookie, csrf, "devices:write")

	// The dry run is enough: before the fix it returned a 200 preview.
	rec := doRequest(t, r, "POST", "/api/bulk", map[string]any{
		"action": "set_auto_update", "value": "beta", "macs": []string{"AABBCCDDEEFF"}, "dry_run": true,
	}, nil, "", pat)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("bulk set_auto_update: status = %d, want 403, body=%s", rec.Code, rec.Body.String())
	}
	for _, action := range []string{"firmware_update", "ota_revert"} {
		rec = doRequest(t, r, "POST", "/api/devices/AABBCCDDEEFF/actions/"+action, map[string]any{"stage": "beta"}, nil, "", pat)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: status = %d, want 403, body=%s", action, rec.Code, rec.Body.String())
		}
	}
	if rec := doRequest(t, r, "POST", "/api/firmware/update", map[string]any{"macs": []string{"AABBCCDDEEFF"}}, nil, "", pat); rec.Code != http.StatusForbidden {
		t.Fatalf("control: POST /api/firmware/update status = %d, want 403", rec.Code)
	}
}

// TestDevicesWritePATKeepsOrdinaryActions: the extra check is limited to the
// firmware-class actions; other devices:write actions and firmware:write PATs
// are not blocked by it.
func TestDevicesWritePATKeepsOrdinaryActions(t *testing.T) {
	r, cookie, csrf := tokensTestRouter(t)
	devicesPAT := mintScopedPAT(t, r, cookie, csrf, "devices:write")
	rec := doRequest(t, r, "POST", "/api/bulk", map[string]any{
		"action": "reboot", "macs": []string{"AABBCCDDEEFF"}, "dry_run": true,
	}, nil, "", devicesPAT)
	if rec.Code == http.StatusForbidden {
		t.Fatalf("bulk reboot with devices:write: got 403, body=%s", rec.Body.String())
	}

	bothPAT := mintScopedPAT(t, r, cookie, csrf, "devices:write", "firmware:write")
	rec = doRequest(t, r, "POST", "/api/bulk", map[string]any{
		"action": "set_auto_update", "value": "beta", "macs": []string{"AABBCCDDEEFF"}, "dry_run": true,
	}, nil, "", bothPAT)
	if rec.Code == http.StatusForbidden {
		t.Fatalf("bulk set_auto_update with firmware:write: got 403, body=%s", rec.Body.String())
	}
}
