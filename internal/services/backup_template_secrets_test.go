package services

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"shellyadmin/internal/models"
)

const templateWithSecrets = `{"auth":{"pass":"device-pw"},"mqtt":{"server":"a:1883","user":"u","pass":"mqtt-pw"},"kvs":{"big":9007199254740993},"gen2_rpc":{"X.Set":{"list":[{"name":"one","password":"p1"},{"name":"two","password":"p2"}]}}}`

func templateBundle(templates map[string]string) BackupExport {
	return BackupExport{
		Version:   3,
		Settings:  models.AppSettings{Subnets: []string{"192.168.1.0/30"}, ScanTimeout: 2, RefreshTimeout: 5, ScanConcurrency: 32},
		Templates: templates,
	}
}

func assertSameJSON(t *testing.T, got, want string) {
	t.Helper()
	parse := func(raw string) (out any) {
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.UseNumber()
		if err := decoder.Decode(&out); err != nil {
			t.Fatalf("decode %q: %v", raw, err)
		}
		return out
	}
	if !reflect.DeepEqual(parse(got), parse(want)) {
		t.Fatalf("template = %s\nwant %s", got, want)
	}
}

func TestRedactedImportKeepsTemplateSecrets(t *testing.T) {
	database, service := testService(t)
	if err := database.SaveTemplate("base", templateWithSecrets, ""); err != nil {
		t.Fatal(err)
	}
	redacted, err := service.ExportBackup(false)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"device-pw", "mqtt-pw", `p1`, `p2`} {
		if strings.Contains(redacted.Templates["base"], secret) {
			t.Fatalf("redacted export contains %q", secret)
		}
	}
	// Non-secret edits in the bundle are applied, secrets stay.
	bundle := templateBundle(map[string]string{"base": strings.Replace(redacted.Templates["base"], "a:1883", "b:1883", 1)})
	if _, err := service.ImportBackup(bundle, true); err != nil {
		t.Fatalf("ImportBackup(redacted) error = %v", err)
	}
	got, _, err := database.GetTemplate("base")
	if err != nil {
		t.Fatal(err)
	}
	assertSameJSON(t, got, strings.Replace(templateWithSecrets, "a:1883", "b:1883", 1))
}

func TestRedactedImportRejectsUnrestorableTemplateSecrets(t *testing.T) {
	const stored = `{"gen2_rpc":{"X.Set":{"list":[{"name":"one","password":"p1"},{"name":"two","password":"p2"}]}}}`
	cases := map[string]struct{ stored, incoming string }{
		"unknown template":             {"", `{"auth":{"pass":"[redacted]"}}`},
		"section not stored":           {`{"sys":{}}`, `{"auth":{"pass":"[redacted]"}}`},
		"stored value already damaged": {`{"auth":{"pass":"[redacted]"}}`, `{"auth":{"pass":"[redacted]"}}`},
		"reordered list":               {stored, `{"gen2_rpc":{"X.Set":{"list":[{"name":"two","password":"[redacted]"},{"name":"one","password":"[redacted]"}]}}}`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			database, service := testService(t)
			if tc.stored != "" {
				if err := database.SaveTemplate("base", tc.stored, ""); err != nil {
					t.Fatal(err)
				}
			}
			for _, apply := range []bool{false, true} {
				_, err := service.ImportBackup(templateBundle(map[string]string{"base": tc.incoming}), apply)
				if err == nil || !strings.Contains(err.Error(), "[redacted]") {
					t.Fatalf("apply=%t error = %v, want placeholder error", apply, err)
				}
			}
			if got, _, _ := database.GetTemplate("base"); got != tc.stored {
				t.Fatalf("stored template changed to %q", got)
			}
		})
	}
}

func TestImportWithSecretsStoresTemplateUnchanged(t *testing.T) {
	database, service := testService(t)
	if _, err := service.ImportBackup(templateBundle(map[string]string{"base": templateWithSecrets}), true); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := database.GetTemplate("base"); got != templateWithSecrets {
		t.Fatalf("template = %s", got)
	}
}

func TestRedactedPlaceholderIsNeverSavedOrProvisioned(t *testing.T) {
	_, service := testService(t)
	damaged := map[string]interface{}{"auth": map[string]interface{}{"pass": "[redacted]"}}
	if err := service.SaveTemplate("base", `{"auth":{"pass":"[redacted]"}}`, ""); err == nil || !strings.Contains(err.Error(), "auth.pass") {
		t.Fatalf("SaveTemplate error = %v, want one naming auth.pass", err)
	}
	// The address is never contacted: validation runs before any device access.
	if _, err := service.Provision(context.Background(), []string{"192.168.1.1"}, damaged, ""); err == nil || !strings.Contains(err.Error(), "auth.pass") {
		t.Fatalf("Provision error = %v, want one naming auth.pass", err)
	}
}
