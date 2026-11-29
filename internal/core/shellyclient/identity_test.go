package shellyclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// fakeHost answers /shelly with the given MAC and challenges every /rpc call
// with Digest. It counts requests that carried an Authorization header.
func fakeHost(t *testing.T, mac string, shelly401 bool) (*httptest.Server, *int32) {
	t.Helper()
	var authSeen int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			atomic.AddInt32(&authSeen, 1)
		}
		if r.URL.Path == "/shelly" && !shelly401 {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"mac":"` + mac + `","gen":2}`))
			return
		}
		w.Header().Set("WWW-Authenticate", `Digest realm="shelly", nonce="abc", algorithm=SHA-256, qop="auth"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	return srv, &authSeen
}

// TestExpectedMACWithholdsCredentialsFromOtherHost: the stored IP now belongs
// to a host reporting another MAC. No Authorization header may reach it.
func TestExpectedMACWithholdsCredentialsFromOtherHost(t *testing.T) {
	srv, authSeen := fakeHost(t, "BBBBBBBBBBBB", false)
	c := New(Options{Timeout: 2 * time.Second, Username: "admin", Password: "secret", ExpectedMAC: "AA:AA:AA:AA:AA:AA"})
	_, err := c.RPC(context.Background(), extractHostFromTestURL(t, srv.URL), "Shelly.GetConfig", nil)
	if !errors.Is(err, ErrIdentityMismatch) {
		t.Fatalf("err = %v, want ErrIdentityMismatch", err)
	}
	if n := atomic.LoadInt32(authSeen); n != 0 {
		t.Fatalf("host received %d request(s) with an Authorization header", n)
	}
}

// TestExpectedMACAllowsTheRightDevice: same flow with the matching MAC (in a
// different notation) proceeds to Digest auth as before.
func TestExpectedMACAllowsTheRightDevice(t *testing.T) {
	srv, authSeen := fakeHost(t, "AAAAAAAAAAAA", false)
	c := New(Options{Timeout: 2 * time.Second, Username: "admin", Password: "secret", ExpectedMAC: "aa:aa:aa:aa:aa:aa"})
	_, err := c.RPC(context.Background(), extractHostFromTestURL(t, srv.URL), "Shelly.GetConfig", nil)
	if errors.Is(err, ErrIdentityMismatch) {
		t.Fatalf("matching MAC rejected: %v", err)
	}
	if atomic.LoadInt32(authSeen) == 0 {
		t.Fatal("matching device never received the Digest retry")
	}
}

// TestProbeNeverAnswers401WithCredentials: /shelly is unauthenticated on a
// Shelly, so a host that challenges it gets no Digest response.
func TestProbeNeverAnswers401WithCredentials(t *testing.T) {
	srv, authSeen := fakeHost(t, "", true)
	c := New(Options{Timeout: 2 * time.Second, Username: "admin", Password: "secret"})
	if _, err := c.Probe(context.Background(), extractHostFromTestURL(t, srv.URL)); !errors.Is(err, ErrAuthRequired) {
		t.Fatalf("err = %v, want ErrAuthRequired", err)
	}
	if n := atomic.LoadInt32(authSeen); n != 0 {
		t.Fatalf("probe sent credentials %d time(s)", n)
	}
}
