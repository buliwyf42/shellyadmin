package services

import (
	"encoding/json"
	"testing"

	"shellyadmin/internal/models"
)

// ConfirmScan reads its devices back from the scan job's JSON result, where
// json:"-" fields do not survive. An incomplete probe (config or status read
// failed) used to be stored as a good row with an empty snapshot, and every
// confirmed device lost its raw config/status until the next refresh.
func TestConfirmScanKeepsRowOnIncompleteProbeAndRawData(t *testing.T) {
	database, service := testService(t)
	power := 23.1
	for _, d := range []models.Device{
		{MAC: "AA:BB:CC:00:00:18", IP: "10.0.0.18", Name: "slow-plug", Gen: 3, PowerW: &power,
			RawStatus: `{"switch:0":{"apower":23.1}}`, RawConfig: `{"sys":{}}`},
		{MAC: "AA:BB:CC:00:00:19", IP: "10.0.0.19", Name: "good-plug", Gen: 3,
			RawStatus: `{"switch:0":{"apower":5}}`, RawConfig: `{"sys":{"x":1}}`},
	} {
		if err := database.UpsertDevice(d); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	// What the scan job stores: the probe of the slow plug failed on
	// Shelly.GetStatus after it answered /shelly on a new address.
	body, _ := json.Marshal(ScanJobResult{Pending: []models.Device{
		{MAC: "AA:BB:CC:00:00:18", IP: "10.0.0.28", Name: "slow-plug", Gen: 3, ProbeError: "Shelly.GetStatus: timeout"},
		{MAC: "AA:BB:CC:00:00:19", IP: "10.0.0.19", Name: "good-plug", Gen: 3, RawStatus: "ignored", RawConfig: "ignored"},
	}})
	id, err := database.CreateJob("scan", "never", "{}", 2)
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	if err := database.CompleteJob(id, "done", string(body), "", 2, 2); err != nil {
		t.Fatalf("CompleteJob: %v", err)
	}
	if _, err := service.ConfirmScan(nil); err != nil {
		t.Fatalf("ConfirmScan: %v", err)
	}

	rows, _ := database.ListDevices()
	byMAC := map[string]models.Device{}
	for _, r := range rows {
		byMAC[r.MAC] = r
	}
	slow := byMAC["AA:BB:CC:00:00:18"]
	if slow.IP != "10.0.0.28" {
		t.Errorf("slow plug IP = %q, want the address the scan found", slow.IP)
	}
	if slow.PowerW == nil || *slow.PowerW != power || slow.RawStatus == "" {
		t.Errorf("slow plug snapshot replaced: power_w=%v raw_status=%q", slow.PowerW, slow.RawStatus)
	}
	if slow.LastRefreshOK || slow.LastRefreshError != "Shelly.GetStatus: timeout" || !slow.Online {
		t.Errorf("slow plug ok=%v online=%v error=%q, want the failed call recorded on an online row",
			slow.LastRefreshOK, slow.Online, slow.LastRefreshError)
	}
	good := byMAC["AA:BB:CC:00:00:19"]
	if !good.LastRefreshOK || good.RawStatus != `{"switch:0":{"apower":5}}` || good.RawConfig != `{"sys":{"x":1}}` {
		t.Errorf("good plug ok=%v raw_status=%q raw_config=%q, want ok and the stored raw data kept",
			good.LastRefreshOK, good.RawStatus, good.RawConfig)
	}
}
