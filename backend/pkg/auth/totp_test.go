package auth

import (
	"encoding/base32"
	"strings"
	"testing"
	"time"
)

func TestTOTP(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("failed to generate secret: %v", err)
	}

	if len(secret) == 0 {
		t.Error("secret should not be empty")
	}

	// URI generation
	uri := TOTPProvisioningURI(secret, "testuser", "VNOJ")
	if !strings.HasPrefix(uri, "otpauth://totp/") {
		t.Errorf("invalid provisioning URI: %s", uri)
	}

	// Since we can't easily guess the current code without using the same logic,
	// we will manually generate an HOTP and verify it.
	now := time.Now().Unix()
	counter := uint64(now / TOTPPeriod)
	// Decode secret for our test
	key, _ := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
	code := generateHOTP(key, counter)

	if !VerifyTOTP(secret, code) {
		t.Error("VerifyTOTP failed with valid code")
	}

	if VerifyTOTP(secret, "000000") && code != "000000" {
		t.Error("VerifyTOTP accepted invalid code")
	}
}

func TestScratchCodes(t *testing.T) {
	codes, err := GenerateScratchCodes()
	if err != nil {
		t.Fatalf("failed to generate scratch codes: %v", err)
	}

	if len(codes) != ScratchCodeCount {
		t.Errorf("expected %d codes, got %d", ScratchCodeCount, len(codes))
	}

	encoded := EncodeScratchCodes(codes)
	if encoded == "" {
		t.Error("encoded codes should not be empty")
	}

	decoded, err := DecodeScratchCodes(encoded)
	if err != nil {
		t.Fatalf("failed to decode scratch codes: %v", err)
	}

	if len(decoded) != len(codes) {
		t.Errorf("decoded length %d doesn't match original %d", len(decoded), len(codes))
	}

	validCode := codes[0]
	updatedEncoded, ok := UseScratchCode(encoded, validCode)
	if !ok {
		t.Error("expected UseScratchCode to succeed with valid code")
	}

	// Use it again should fail
	_, ok = UseScratchCode(updatedEncoded, validCode)
	if ok {
		t.Error("expected UseScratchCode to fail with already used code")
	}
}
