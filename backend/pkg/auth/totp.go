package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"
)

const (
	TOTPDigits    = 6
	TOTPPeriod    = 30 // seconds
	TOTPSecretLen = 20 // bytes (160 bits)
	TOTPSkew      = 1  // allow ±1 period
)

// GenerateTOTPSecret creates a new random base32-encoded secret.
func GenerateTOTPSecret() (string, error) {
	buf := make([]byte, TOTPSecretLen)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("totp: generate secret: %w", err)
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(buf), nil
}

// TOTPProvisioningURI builds an otpauth:// URI for QR code generation.
func TOTPProvisioningURI(secret, username, issuer string) string {
	params := url.Values{}
	params.Set("secret", secret)
	params.Set("issuer", issuer)
	params.Set("algorithm", "SHA1")
	params.Set("digits", fmt.Sprintf("%d", TOTPDigits))
	params.Set("period", fmt.Sprintf("%d", TOTPPeriod))

	u := url.URL{
		Scheme:   "otpauth",
		Host:     "totp",
		Path:     fmt.Sprintf("/%s:%s", issuer, username),
		RawQuery: params.Encode(),
	}
	return u.String()
}

// GenerateTOTPCodeForTime returns the HOTP code for a given timestamp (used in tests).
func GenerateTOTPCodeForTime(secret string, t int64) string {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(
		strings.ToUpper(strings.TrimSpace(secret)),
	)
	if err != nil {
		return ""
	}
	counter := uint64(t / TOTPPeriod)
	return generateHOTP(key, counter)
}

// VerifyTOTP checks a TOTP code against the secret, allowing ±TOTPSkew periods.
func VerifyTOTP(secret, code string) bool {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(
		strings.ToUpper(strings.TrimSpace(secret)),
	)
	if err != nil {
		return false
	}

	now := time.Now().Unix()
	for i := -TOTPSkew; i <= TOTPSkew; i++ {
		counter := uint64((now / TOTPPeriod) + int64(i))
		if generateHOTP(key, counter) == code {
			return true
		}
	}
	return false
}

// generateHOTP computes an HOTP code per RFC 4226.
func generateHOTP(key []byte, counter uint64) string {
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, counter)

	mac := hmac.New(sha1.New, key)
	mac.Write(buf)
	sum := mac.Sum(nil)

	offset := sum[len(sum)-1] & 0x0F
	truncated := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7FFFFFFF

	code := truncated % uint32(math.Pow10(TOTPDigits))
	return fmt.Sprintf("%0*d", TOTPDigits, code)
}
