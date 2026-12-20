package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/pbkdf2"
)

// BcryptCost is the work factor for new hashes.
const BcryptCost = 12

var (
	ErrUnknownHashFormat = errors.New("auth: unknown password hash format")
	ErrPasswordTooLong   = errors.New("auth: password exceeds 72 bytes")
)

// HashPassword hashes a plaintext password with bcrypt.
func HashPassword(plain string) (string, error) {
	if len(plain) > 72 {
		// bcrypt silently truncates past 72 bytes; reject instead of hashing a prefix.
		return "", ErrPasswordTooLong
	}
	h, err := bcrypt.GenerateFromPassword([]byte(plain), BcryptCost)
	if err != nil {
		return "", err
	}
	return string(h), nil
}

// VerifyPassword checks plain against hash. It accepts both bcrypt hashes and
// legacy Django pbkdf2_sha256 hashes so migrated accounts can still log in.
func VerifyPassword(hash, plain string) bool {
	if strings.HasPrefix(hash, "pbkdf2_sha256$") {
		ok, err := verifyDjangoPBKDF2(hash, plain)
		return err == nil && ok
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain)) == nil
}

// NeedsRehash reports whether a verified hash should be replaced with a fresh
// bcrypt hash — true for legacy Django hashes and for bcrypt below BcryptCost.
func NeedsRehash(hash string) bool {
	if strings.HasPrefix(hash, "pbkdf2_sha256$") {
		return true
	}
	cost, err := bcrypt.Cost([]byte(hash))
	if err != nil {
		return true
	}
	return cost < BcryptCost
}

// verifyDjangoPBKDF2 parses Django's "pbkdf2_sha256$<iterations>$<salt>$<b64hash>".
func verifyDjangoPBKDF2(hash, plain string) (bool, error) {
	parts := strings.Split(hash, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2_sha256" {
		return false, ErrUnknownHashFormat
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter <= 0 {
		return false, ErrUnknownHashFormat
	}
	want, err := base64.StdEncoding.DecodeString(parts[3])
	if err != nil {
		return false, ErrUnknownHashFormat
	}
	got := pbkdf2.Key([]byte(plain), []byte(parts[2]), iter, len(want), sha256.New)
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
