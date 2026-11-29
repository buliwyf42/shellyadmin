package jobs

import (
	"context"
	"strings"
	"testing"

	"shellyadmin/internal/models"
)

type scanInventoryStore struct {
	scanStatusStore
	inventory []models.Device
}

func (s *scanInventoryStore) ListDevices() ([]models.Device, error) { return s.inventory, nil }

// TestScanStatusFlagsKnownDeviceOnNewIP: a known MAC answering on another
// address must be visible before ConfirmScan moves the row, and the
// credentials bound to it, to that address.
func TestScanStatusFlagsKnownDeviceOnNewIP(t *testing.T) {
	store := &scanInventoryStore{
		scanStatusStore: scanStatusStore{job: models.Job{
			ID: 1, Type: "scan", Status: "done",
			Payload: `{"existing_macs":["AA:AA:AA:AA:AA:01","AA:AA:AA:AA:AA:02"]}`,
			Result: `{"pending":[{"mac":"AA:AA:AA:AA:AA:01","ip":"192.168.1.66"},` +
				`{"mac":"AA:AA:AA:AA:AA:02","ip":"192.168.1.11"},{"mac":"AA:AA:AA:AA:AA:03","ip":"192.168.1.12"}]}`,
		}},
		inventory: []models.Device{
			{MAC: "AA:AA:AA:AA:AA:01", IP: "192.168.1.10"},
			{MAC: "AA:AA:AA:AA:AA:02", IP: "192.168.1.11"},
		},
	}
	status, err := New(store, &installHost{ctx: context.Background()}).ScanStatus()
	if err != nil {
		t.Fatalf("ScanStatus: %v", err)
	}
	byMAC := map[string]map[string]any{}
	for _, p := range status.Pending {
		byMAC[p["mac"].(string)] = p
	}
	if moved := byMAC["AA:AA:AA:AA:AA:01"]; moved["ip_changed"] != true || moved["previous_ip"] != "192.168.1.10" {
		t.Fatalf("moved device not flagged: %v", moved)
	}
	for _, mac := range []string{"AA:AA:AA:AA:AA:02", "AA:AA:AA:AA:AA:03"} {
		if _, ok := byMAC[mac]["ip_changed"]; ok {
			t.Fatalf("%s flagged although its address did not change: %v", mac, byMAC[mac])
		}
	}
}

// TestMarkIdentityMismatchKeepsRowIdentity: a stored IP that now answers as
// another Shelly must not overwrite the row with the other device's data.
func TestMarkIdentityMismatchKeepsRowIdentity(t *testing.T) {
	row := models.Device{MAC: "AA:AA:AA:AA:AA:01", IP: "192.168.1.10", Name: "kitchen", Online: true}
	other := &models.Device{MAC: "BB:BB:BB:BB:BB:02", IP: "192.168.1.10", Name: "garage"}

	if !markIdentityMismatch(&row, other, "2026-11-29T12:00:00Z") {
		t.Fatal("mismatch not detected")
	}
	if row.MAC != "AA:AA:AA:AA:AA:01" || row.Name != "kitchen" || row.LastRefreshOK {
		t.Fatalf("row changed identity or reports success: %+v", row)
	}
	if !strings.HasPrefix(row.LastRefreshError, identityMismatchPrefix) {
		t.Fatalf("LastRefreshError = %q", row.LastRefreshError)
	}
	same := &models.Device{MAC: "aaaaaaaaaa01"}
	if markIdentityMismatch(&models.Device{MAC: "AA:AA:AA:AA:AA:01"}, same, "") {
		t.Fatal("same MAC in another notation reported as mismatch")
	}
}
