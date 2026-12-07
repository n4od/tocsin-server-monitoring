package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
)

// NewSessionToken returns a high-entropy browser session token. Only its
// SHA-256 hash is stored, so a database read cannot mint a cookie.
func NewSessionToken() (string, error) {
	return randomToken(32)
}

// NewCSRFToken returns a synchronizer token for a session.
func NewCSRFToken() (string, error) {
	return randomToken(32)
}

// HashSessionToken returns the lookup digest for a session or CSRF token.
func HashSessionToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func randomToken(n int) (string, error) {
	raw := make([]byte, n)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}
