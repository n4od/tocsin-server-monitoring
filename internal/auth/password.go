// Package auth provides agent tokens, dashboard credentials and sessions.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

// PasswordParams tunes argon2id. The defaults follow OWASP's recommended
// argon2id floor with headroom for a small self-hosted box: 64 MiB, 3
// iterations and 2 lanes.
type PasswordParams struct {
	Memory     uint32
	Time       uint32
	Threads    uint8
	SaltLength uint32
	KeyLength  uint32
}

// DefaultPasswordParams are used for every newly stored password.
var DefaultPasswordParams = PasswordParams{
	Memory:     64 * 1024,
	Time:       3,
	Threads:    2,
	SaltLength: 16,
	KeyLength:  32,
}

// Password length bounds. The upper bound prevents a malicious client from
// making the hub hash an arbitrarily large body.
const (
	MinPasswordLength = 10
	MaxPasswordLength = 1024
)

// ErrInvalidPasswordHash means an encoded hash was malformed.
var ErrInvalidPasswordHash = errors.New("invalid password hash")

// ValidatePassword enforces a minimum length and rejects whitespace-only
// secrets. Length is counted in bytes, which is what argon2 hashes.
func ValidatePassword(password string) error {
	if len(password) < MinPasswordLength {
		return fmt.Errorf("password must be at least %d characters", MinPasswordLength)
	}
	if len(password) > MaxPasswordLength {
		return fmt.Errorf("password must be at most %d characters", MaxPasswordLength)
	}
	if strings.TrimSpace(password) == "" {
		return errors.New("password must not be only whitespace")
	}
	return nil
}

// HashPassword derives an argon2id PHC string with the default parameters.
func HashPassword(password string) (string, error) {
	return HashPasswordWithParams(password, DefaultPasswordParams)
}

// HashPasswordWithParams is HashPassword with explicit parameters, used by
// tests to keep the suite fast.
func HashPasswordWithParams(password string, p PasswordParams) (string, error) {
	if err := ValidatePassword(password); err != nil {
		return "", err
	}
	if p.Memory == 0 || p.Time == 0 || p.Threads == 0 || p.SaltLength < 8 || p.KeyLength < 16 {
		return "", errors.New("invalid argon2 parameters")
	}

	salt := make([]byte, p.SaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, p.Time, p.Memory, p.Threads, p.KeyLength)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.Memory, p.Time, p.Threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

// VerifyPassword checks password against an encoded argon2id hash. A
// malformed hash is an error; a well-formed but non-matching hash returns
// (false, nil). The comparison is constant time.
func VerifyPassword(encoded, password string) (bool, error) {
	p, salt, want, err := decodePasswordHash(encoded)
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(password), salt, p.Time, p.Memory, p.Threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

func decodePasswordHash(encoded string) (PasswordParams, []byte, []byte, error) {
	var p PasswordParams
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return p, nil, nil, ErrInvalidPasswordHash
	}
	version, err := strconv.Atoi(strings.TrimPrefix(parts[2], "v="))
	if err != nil || version != argon2.Version {
		return p, nil, nil, ErrInvalidPasswordHash
	}

	for _, field := range strings.Split(parts[3], ",") {
		k, v, ok := strings.Cut(field, "=")
		if !ok {
			return p, nil, nil, ErrInvalidPasswordHash
		}
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			return p, nil, nil, ErrInvalidPasswordHash
		}
		switch k {
		case "m":
			p.Memory = uint32(n)
		case "t":
			p.Time = uint32(n)
		case "p":
			p.Threads = uint8(n)
		default:
			return p, nil, nil, ErrInvalidPasswordHash
		}
	}
	if p.Memory == 0 || p.Time == 0 || p.Threads == 0 {
		return p, nil, nil, ErrInvalidPasswordHash
	}
	if p.Memory > 1024*1024 || p.Time > 20 || p.Threads > 32 {
		// Refuse absurd parameters from a corrupted row rather than
		// allocating unbounded memory on login.
		return p, nil, nil, ErrInvalidPasswordHash
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 8 {
		return p, nil, nil, ErrInvalidPasswordHash
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) < 16 {
		return p, nil, nil, ErrInvalidPasswordHash
	}
	return p, salt, key, nil
}

// DummyPasswordHash is a syntactically valid argon2id hash used to spend the
// same CPU time when a username does not exist. Its salt and digest are zero
// bytes and it must never be accepted as a real credential.
const DummyPasswordHash = "$argon2id$v=19$m=65536,t=3,p=2$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

// VerifyDummy performs a throw-away password verification for unknown users.
func VerifyDummy(password string) {
	_, _ = VerifyPassword(DummyPasswordHash, password)
}
