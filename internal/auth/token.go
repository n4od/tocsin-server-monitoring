// Package auth provides agent token generation and hashing.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
)

// TokenPrefix makes tokens recognisable in logs and secret scanners.
const TokenPrefix = "tok_"

// NewToken returns a new random agent token. The token is shown to the
// operator once; only its SHA-256 hash is stored.
func NewToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return TokenPrefix + base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

// HashToken returns the SHA-256 digest used as the database lookup key.
// Tokens are high-entropy random values, so a fast hash is appropriate; this
// is not a password and must never be hashed with argon2 for storage.
func HashToken(token string) []byte {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return sum[:]
}

// ValidToken performs cheap shape validation before touching the database.
func ValidToken(token string) bool {
	token = strings.TrimSpace(token)
	if !strings.HasPrefix(token, TokenPrefix) {
		return false
	}
	if len(token) != len(TokenPrefix)+43 {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(token, TokenPrefix))
	return err == nil
}

// ErrInvalidToken is returned by callers when a token does not parse.
var ErrInvalidToken = errors.New("invalid token")
