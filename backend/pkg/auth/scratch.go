package auth

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
)

const (
	ScratchCodeCount  = 10
	ScratchCodeDigits = 8
)

// GenerateScratchCodes creates a set of one-time backup codes.
func GenerateScratchCodes() ([]string, error) {
	codes := make([]string, ScratchCodeCount)
	max := new(big.Int).Exp(big.NewInt(10), big.NewInt(ScratchCodeDigits), nil)

	for i := range codes {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return nil, fmt.Errorf("scratch: generate: %w", err)
		}
		codes[i] = fmt.Sprintf("%0*d", ScratchCodeDigits, n)
	}
	return codes, nil
}

// EncodeScratchCodes serializes codes to JSON for database storage.
func EncodeScratchCodes(codes []string) string {
	data, _ := json.Marshal(codes)
	return string(data)
}

// DecodeScratchCodes deserializes codes from JSON.
func DecodeScratchCodes(raw string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	var codes []string
	if err := json.Unmarshal([]byte(raw), &codes); err != nil {
		return nil, err
	}
	return codes, nil
}

// UseScratchCode checks if a code is valid and removes it from the list.
// Returns the updated codes list and whether the code was valid.
func UseScratchCode(codesJSON, code string) (string, bool) {
	codes, err := DecodeScratchCodes(codesJSON)
	if err != nil || len(codes) == 0 {
		return codesJSON, false
	}

	for i, c := range codes {
		if c == code {
			// Remove the used code
			updated := append(codes[:i], codes[i+1:]...)
			return EncodeScratchCodes(updated), true
		}
	}
	return codesJSON, false
}
