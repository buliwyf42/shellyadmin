package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSetupRejectsCrossSiteClaims: while unconfigured, a page on another site
// must not be able to create the operator login. Each case is a request shape
// a browser sends cross-origin without a CORS preflight, or one that says
// outright that it came from elsewhere.
func TestSetupRejectsCrossSiteClaims(t *testing.T) {
	body := `{"username":"attacker","password":"bbbbbbbb"}`
	cases := map[string]map[string]string{
		"text/plain fetch":    {"Content-Type": "text/plain;charset=UTF-8"},
		"form post":           {"Content-Type": "application/x-www-form-urlencoded"},
		"no content type":     {},
		"cross-site fetch":    {"Content-Type": "application/json", "Sec-Fetch-Site": "cross-site"},
		"foreign origin":      {"Content-Type": "application/json", "Origin": "https://evil.example"},
		"same-site subdomain": {"Content-Type": "application/json", "Sec-Fetch-Site": "same-site"},
	}
	for name, headers := range cases {
		t.Run(name, func(t *testing.T) {
			r := setupTestRouter(t)
			req := httptest.NewRequest("POST", "/api/setup", strings.NewReader(body))
			for k, v := range headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403, body=%s", rec.Code, rec.Body.String())
			}
			if getSetupStatus(t, r) {
				t.Fatal("instance got configured by a cross-site request")
			}
		})
	}
}

// TestSetupAcceptsSameOriginBrowserRequest: what the SPA itself sends.
func TestSetupAcceptsSameOriginBrowserRequest(t *testing.T) {
	r := setupTestRouter(t)
	req := httptest.NewRequest("POST", "/api/setup", strings.NewReader(`{"username":"admin","password":"correct-horse"}`))
	req.Host = "shellyadmin.home.lan"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://shellyadmin.home.lan")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}
}
