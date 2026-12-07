package auth

import (
	"strings"
	"testing"
)

func TestNewTokenShapeAndUniqueness(t *testing.T) {
	seen := make(map[string]struct{})
	for i := 0; i < 50; i++ {
		token, err := NewToken()
		if err != nil {
			t.Fatal(err)
		}
		if !ValidToken(token) {
			t.Fatalf("generated token is not valid: %q", token)
		}
		if !strings.HasPrefix(token, TokenPrefix) {
			t.Fatalf("token missing prefix: %q", token)
		}
		if _, dup := seen[token]; dup {
			t.Fatalf("duplicate token: %q", token)
		}
		seen[token] = struct{}{}
	}
}

func TestValidTokenRejectsMalformedValues(t *testing.T) {
	cases := []string{
		"",
		"tok_",
		"tokshort",
		"bearer tok_abc",
		"tok_" + strings.Repeat("!", 43),
		"tok_" + strings.Repeat("a", 42),
		"tok_" + strings.Repeat("a", 44),
	}
	for _, c := range cases {
		if ValidToken(c) {
			t.Errorf("ValidToken(%q) = true, want false", c)
		}
	}
}

func TestHashTokenIsStableAndTrimsSpace(t *testing.T) {
	token, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	a := HashToken(token)
	b := HashToken("  " + token + "\n")
	if len(a) != 32 {
		t.Fatalf("hash length = %d, want 32", len(a))
	}
	if string(a) != string(b) {
		t.Fatal("hash should ignore surrounding whitespace")
	}
	other, _ := NewToken()
	if string(HashToken(other)) == string(a) {
		t.Fatal("different tokens produced the same hash")
	}
}
