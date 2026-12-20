package handlers

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func TestGenerateAPIToken(t *testing.T) {
	raw1, prefix1, hash1, err := GenerateAPIToken()
	if err != nil {
		t.Fatalf("GenerateAPIToken error: %v", err)
	}
	if !strings.HasPrefix(raw1, "vnoj_") {
		t.Fatalf("expected vnoj_ prefix, got %q", raw1)
	}
	if len(raw1) != 69 {
		t.Fatalf("expected raw length 69 (5 + 64 hex), got %d", len(raw1))
	}
	if len(prefix1) != 12 {
		t.Fatalf("expected prefix length 12, got %d", len(prefix1))
	}
	if !strings.HasPrefix(raw1, prefix1) {
		t.Fatalf("prefix %q does not match raw %q", prefix1, raw1)
	}
	if len(hash1) != 64 {
		t.Fatalf("expected sha256 hex length 64, got %d", len(hash1))
	}
	sum := sha256.Sum256([]byte(raw1))
	if got := hex.EncodeToString(sum[:]); got != hash1 {
		t.Fatalf("hash mismatch: got %s want %s", hash1, got)
	}

	raw2, _, hash2, err := GenerateAPIToken()
	if err != nil {
		t.Fatalf("second GenerateAPIToken error: %v", err)
	}
	if raw1 == raw2 || hash1 == hash2 {
		t.Fatalf("expected unique tokens across calls")
	}
}

func TestComputeLineDiff(t *testing.T) {
	lines := computeLineDiff("a\nb\nc", "a\nx\nc\nd")
	var eq, del, add int
	for _, l := range lines {
		switch l.Type {
		case "eq":
			eq++
		case "del":
			del++
		case "add":
			add++
		default:
			t.Fatalf("unexpected diff line type: %q", l.Type)
		}
	}
	if eq != 2 || del != 1 || add != 2 {
		t.Fatalf("unexpected diff counts: eq=%d del=%d add=%d lines=%+v", eq, del, add, lines)
	}
}
