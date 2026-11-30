package scanner

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"shellyadmin/internal/core/clock"
	"shellyadmin/internal/core/shellyclient"
)

// Shelly.GetConfig on fw 2.2.x carries enhanced_security under sys.device,
// not at sys level (measured on 12 models). Reading the wrong level left the
// column and the compliance rule permanently empty.
func TestProbeReadsEnhancedSecurityFromSysDevice(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/shelly" {
			_ = json.NewEncoder(w).Encode(map[string]any{"mac": "AABBCCDDEEFF", "gen": 2, "app": "Mini1PMG4"})
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.Unmarshal(body, &req)
		result := map[string]any{}
		if req.Method == "Shelly.GetConfig" {
			result = map[string]any{"sys": map[string]any{"device": map[string]any{
				"name": "x", "enhanced_security": true,
			}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": req.ID, "result": result})
	}))
	defer srv.Close()

	client := shellyclient.New(shellyclient.Options{Timeout: 2 * time.Second})
	dev := ProbeDeviceOnClient(context.Background(), client, srv.Listener.Addr().String(), "", clock.NewFake(time.Unix(0, 0)), nopLog)
	if dev == nil {
		t.Fatal("dev = nil")
	}
	if dev.EnhancedSecurity == nil || !*dev.EnhancedSecurity {
		t.Fatalf("EnhancedSecurity = %v, want true from sys.device.enhanced_security", dev.EnhancedSecurity)
	}
}
