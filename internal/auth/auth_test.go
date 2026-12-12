package auth

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

func fastParams() PasswordParams {
	p := DefaultPasswordParams
	p.Memory = 8 * 1024
	p.Time = 1
	p.Threads = 1
	return p
}

func TestPasswordHashAndVerify(t *testing.T) {
	hash, err := HashPasswordWithParams("correct horse battery", fastParams())
	if err != nil {
		t.Fatal(err)
	}
	if hash == "correct horse battery" || len(hash) < 60 {
		t.Fatalf("unexpected hash %q", hash)
	}
	ok, err := VerifyPassword(hash, "correct horse battery")
	if err != nil || !ok {
		t.Fatalf("VerifyPassword = %v, %v", ok, err)
	}
	ok, err = VerifyPassword(hash, "wrong password")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("wrong password accepted")
	}

	// The dummy hash must be structurally valid so unknown-user logins do
	// the same work, but must never match.
	if _, err := VerifyPassword(DummyPasswordHash, "anything"); err != nil {
		t.Fatalf("dummy hash malformed: %v", err)
	}
	if ok, _ := VerifyPassword(DummyPasswordHash, ""); ok {
		t.Fatal("dummy hash accepted a password")
	}
}

func TestPasswordPolicy(t *testing.T) {
	for _, pw := range []string{"", "short", "          "} {
		if err := ValidatePassword(pw); err == nil {
			t.Fatalf("password %q accepted", pw)
		}
	}
	if err := ValidatePassword("long enough"); err != nil {
		t.Fatal(err)
	}
}

func TestTOTPVectorAndReplayWindow(t *testing.T) {
	// RFC 6238 SHA-1 seed "12345678901234567890" at T=59 gives 8-digit
	// 94287082, i.e. six-digit 287082.
	const secret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	at := time.Unix(59, 0)
	code, err := TOTPCode(secret, at)
	if err != nil {
		t.Fatal(err)
	}
	if code != "287082" {
		t.Fatalf("code = %q, want 287082", code)
	}
	step, ok := VerifyTOTP(secret, code, at, 0)
	if !ok || step != TOTPStepAt(at) {
		t.Fatalf("VerifyTOTP = %d, %v", step, ok)
	}
	if _, ok := VerifyTOTP(secret, "000000", at, 0); ok {
		t.Fatal("wrong code accepted")
	}
	if _, ok := VerifyTOTP(secret, code, at.Add(-2*TOTPStep), 0); ok {
		t.Fatal("code accepted outside the window")
	}
	if _, ok := VerifyTOTP(secret, code, at.Add(-TOTPStep), 1); !ok {
		t.Fatal("code rejected inside the one-step skew window")
	}
	if url := OTPAuthURL("Tocsin", "admin", secret); url == "" ||
		url[:15] != "otpauth://totp/" {
		t.Fatalf("otpauth url = %q", url)
	}
}

func TestLimiterLocksAndExpires(t *testing.T) {
	l := NewLimiter(3, time.Minute, 2*time.Minute)
	now := time.Now()
	l.now = func() time.Time { return now }

	key := "login|1.2.3.4|admin"
	for i := 0; i < 3; i++ {
		if ok, _ := l.Check(key); !ok {
			t.Fatalf("locked before attempt %d", i)
		}
		l.Fail(key)
	}
	if ok, retry := l.Check(key); ok || retry <= 0 {
		t.Fatalf("expected lockout, ok=%v retry=%v", ok, retry)
	}
	now = now.Add(2*time.Minute + time.Second)
	if ok, _ := l.Check(key); !ok {
		t.Fatal("still locked after lockout elapsed")
	}

	l.Fail(key)
	l.Reset(key)
	if ok, _ := l.Check(key); !ok {
		t.Fatal("reset did not clear failures")
	}
}

func TestBootstrapTokenIsOneShot(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "tocsin.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	token, created, err := EnsureBootstrap(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if !created || token == "" {
		t.Fatalf("EnsureBootstrap = %q, %v", token, created)
	}
	if !BootstrapAvailable(ctx, st, time.Hour) {
		t.Fatal("bootstrap not available after creation")
	}

	if err := ConsumeBootstrap(ctx, st, "setup_wrong", time.Hour); err == nil {
		t.Fatal("wrong setup token accepted")
	}
	if err := ConsumeBootstrap(ctx, st, token, time.Hour); err != nil {
		t.Fatalf("ConsumeBootstrap: %v", err)
	}
	if err := ConsumeBootstrap(ctx, st, token, time.Hour); err == nil {
		t.Fatal("setup token reused")
	}
	if BootstrapAvailable(ctx, st, time.Hour) {
		t.Fatal("bootstrap still available after use")
	}

	// A restart (or another EnsureBootstrap call) issues a fresh token.
	token2, created, err := EnsureBootstrap(ctx, st)
	if err != nil || !created || token2 == token {
		t.Fatalf("rotate = %q, %v, %v", token2, created, err)
	}
}

func TestBootstrapExpires(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "tocsin.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	token, _, err := EnsureBootstrap(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if err := ConsumeBootstrap(ctx, st, token, time.Nanosecond); err == nil {
		t.Fatal("expired setup token accepted")
	}
}

func TestSessionTokens(t *testing.T) {
	a, err := NewSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("session tokens repeat")
	}
	if len(HashSessionToken(a)) != 32 {
		t.Fatal("session hash is not sha-256")
	}
}
