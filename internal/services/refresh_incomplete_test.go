package services

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"shellyadmin/internal/models"
)

// A device that answers /shelly but fails Shelly.GetStatus (a slow plug that
// times out) must not have its stored snapshot replaced by an empty one and
// reported as a successful refresh: that blanked power_w, MQTT, cloud and
// compliance fields until the next good refresh.
func TestRefreshKeepsSnapshotWhenGetStatusFails(t *testing.T) {
	const mac = "AA:BB:CC:00:00:18"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/shelly" {
			_ = json.NewEncoder(w).Encode(map[string]any{"mac": "AABBCC000018", "gen": 3, "app": "PlugMG3"})
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.Unmarshal(body, &req)
		if req.Method == "Shelly.GetStatus" {
			http.Error(w, "busy", http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": req.ID, "result": map[string]any{}})
	}))
	defer srv.Close()

	power := 23.1
	seed := models.Device{
		MAC: mac, IP: srv.Listener.Addr().String(), Name: "plug", Gen: 3, Online: true,
		LastRefreshOK: true, PowerW: &power,
		RawStatus: `{"switch:0":{"apower":23.1}}`, RawConfig: `{"sys":{}}`,
	}

	for name, refresh := range map[string]func(*AppService) error{
		"single": func(s *AppService) error { _, err := s.RefreshDevice(context.Background(), mac); return err },
		"all":    func(s *AppService) error { _, err := s.RefreshDevices(context.Background()); return err },
	} {
		t.Run(name, func(t *testing.T) {
			database, service := testService(t)
			_ = database.SaveSettings(models.AppSettings{Subnets: []string{"10.0.0.0/30"}, ScanTimeout: 2, RefreshTimeout: 2, ScanConcurrency: 4})
			if err := database.UpsertDevice(seed); err != nil {
				t.Fatalf("seed: %v", err)
			}
			if err := refresh(service); err != nil {
				t.Fatalf("refresh: %v", err)
			}
			rows, _ := database.ListDevices()
			if len(rows) != 1 {
				t.Fatalf("rows = %d", len(rows))
			}
			got := rows[0]
			if got.PowerW == nil || *got.PowerW != power || got.RawStatus != seed.RawStatus {
				t.Fatalf("snapshot replaced: power_w=%v raw_status=%q", got.PowerW, got.RawStatus)
			}
			if got.LastRefreshOK || !strings.Contains(got.LastRefreshError, "Shelly.GetStatus") || !got.Online {
				t.Fatalf("ok=%v online=%v error=%q, want a failed refresh naming Shelly.GetStatus on an online device",
					got.LastRefreshOK, got.Online, got.LastRefreshError)
			}
		})
	}
}

// The bulk refresh used to write its results through UpsertDevices, the
// scan-confirm write, which stamps every row as a successful online refresh.
// An unreachable device therefore never recorded a miss and never went
// offline, however often the refresh failed.
func TestRefreshAllRecordsUnreachableDevice(t *testing.T) {
	database, service := testService(t)
	_ = database.SaveSettings(models.AppSettings{Subnets: []string{"10.0.0.0/30"}, ScanTimeout: 2, RefreshTimeout: 1, ScanConcurrency: 4})
	// Port 1 on loopback refuses the connection at once.
	if err := database.UpsertDevice(models.Device{MAC: "AA:BB:CC:00:00:01", IP: "127.0.0.1:1", Name: "gone", Gen: 2, Online: true, LastRefreshOK: true}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	for i := 1; i <= 2; i++ {
		if _, err := service.RefreshDevices(context.Background()); err != nil {
			t.Fatalf("refresh %d: %v", i, err)
		}
	}
	rows, _ := database.ListDevices()
	got := rows[0]
	if got.LastRefreshOK || got.ConsecutiveMisses != 2 || got.Online || got.LastRefreshError == "" {
		t.Fatalf("ok=%v misses=%d online=%v error=%q, want two recorded misses and offline",
			got.LastRefreshOK, got.ConsecutiveMisses, got.Online, got.LastRefreshError)
	}
}
