package services

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHashPassword_RoundTrip(t *testing.T) {
	phc, err := HashPassword("correct-horse-battery-staple")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !IsPasswordHash(phc) {
		t.Errorf("expected PHC format, got %q", phc)
	}
	if !strings.HasPrefix(phc, "$argon2id$v=") {
		t.Errorf("unexpected PHC prefix: %q", phc)
	}

	ok, err := VerifyPassword("correct-horse-battery-staple", phc)
	if err != nil {
		t.Fatalf("VerifyPassword: %v", err)
	}
	if !ok {
		t.Errorf("VerifyPassword() = false, want true for matching password")
	}
}

func TestVerifyPassword_RejectsWrongPassword(t *testing.T) {
	phc, _ := HashPassword("right-password")
	ok, err := VerifyPassword("wrong-password", phc)
	if err != nil {
		t.Fatalf("VerifyPassword: %v", err)
	}
	if ok {
		t.Errorf("VerifyPassword() = true, want false")
	}
}

func TestHashPassword_ProducesUniqueSalts(t *testing.T) {
	a, _ := HashPassword("same-input")
	b, _ := HashPassword("same-input")
	if a == b {
		t.Errorf("two hashes of the same password should differ (distinct salts)")
	}
}

func TestVerifyPassword_RejectsBadFormat(t *testing.T) {
	if _, err := VerifyPassword("x", "plaintext-not-a-hash"); err == nil {
		t.Errorf("expected error on non-PHC input")
	}
	if _, err := VerifyPassword("x", "$argon2i$v=19$m=1,t=1,p=1$aaaa$bbbb"); err == nil {
		t.Errorf("expected error on non-argon2id variant")
	}
}

func TestHashPassword_RejectsEmpty(t *testing.T) {
	if _, err := HashPassword(""); err == nil {
		t.Errorf("empty password must not hash")
	}
}

// TestIsLegacyParameters locks T6's behaviour: hashes produced with the
// current defaults are NOT legacy; a hand-crafted hash with the v0.2.x
// m=64MiB parameter IS legacy. Non-argon2id strings return false (the
// helper is "is the parameter set below the floor", not a general
// validity check).
func TestIsLegacyParameters(t *testing.T) {
	current, err := HashPassword("test-current")
	if err != nil {
		t.Fatalf("HashPassword error = %v", err)
	}
	if IsLegacyParameters(current) {
		t.Errorf("freshly hashed password reported as legacy: %s", current)
	}
	legacy := "$argon2id$v=19$m=65536,t=2,p=1$YWFhYWFhYWFhYWFhYWFhYQ$YWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWE"
	if !IsLegacyParameters(legacy) {
		t.Errorf("v0.2.x-shaped m=64MiB hash should be flagged as legacy: %s", legacy)
	}
	if IsLegacyParameters("not a phc string") {
		t.Errorf("non-PHC input should not be flagged as legacy")
	}
	if IsLegacyParameters("$bcrypt$2y$10$ldsmaSGDSGklfsfkl") {
		t.Errorf("non-argon2id PHC should not be flagged as legacy")
	}
}

// TestVerifyPasswordCapsConcurrentDerivations: each derivation allocates the
// hash's memory parameter (96 MiB), and login runs one per request before any
// lockout check. Many parallel logins must not run more than
// maxConcurrentArgon derivations at once.
func TestVerifyPasswordCapsConcurrentDerivations(t *testing.T) {
	phc, err := HashPassword("correct-horse")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	var inFlight, peak int32
	orig := argonIDKey
	argonIDKey = func(_, _ []byte, _, _ uint32, _ uint8, keyLen uint32) []byte {
		n := atomic.AddInt32(&inFlight, 1)
		for {
			p := atomic.LoadInt32(&peak)
			if n <= p || atomic.CompareAndSwapInt32(&peak, p, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		atomic.AddInt32(&inFlight, -1)
		return make([]byte, keyLen)
	}
	t.Cleanup(func() { argonIDKey = orig })

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = VerifyPassword("wrong", phc)
		}()
	}
	wg.Wait()
	if got := atomic.LoadInt32(&peak); got > maxConcurrentArgon {
		t.Fatalf("peak concurrent derivations = %d, want <= %d", got, maxConcurrentArgon)
	}
}
