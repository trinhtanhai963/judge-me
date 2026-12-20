package auth

import (
	"testing"
	"time"
)

func TestPasswordHashRoundtrip(t *testing.T) {
	hash, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !VerifyPassword(hash, "correct horse battery") {
		t.Error("valid password rejected")
	}
	if VerifyPassword(hash, "wrong password") {
		t.Error("wrong password accepted")
	}
	if NeedsRehash(hash) {
		t.Error("fresh bcrypt hash flagged for rehash")
	}
}

func TestPasswordTooLong(t *testing.T) {
	long := make([]byte, 73)
	for i := range long {
		long[i] = 'a'
	}
	if _, err := HashPassword(string(long)); err != ErrPasswordTooLong {
		t.Errorf("got %v, want ErrPasswordTooLong", err)
	}
}

func TestDjangoPBKDF2(t *testing.T) {
	// Real Django-format hash: pbkdf2_hmac_sha256("testpass123", "SALTsalt123456", 260000, 32).
	const hash = "pbkdf2_sha256$260000$SALTsalt123456$BNBuWsAZxOA0ZYrkIbEahp5ziCpy1hi0aYQ+BwsTzCw="
	if !VerifyPassword(hash, "testpass123") {
		t.Error("valid Django password rejected")
	}
	if VerifyPassword(hash, "testpass124") {
		t.Error("wrong Django password accepted")
	}
	if !NeedsRehash(hash) {
		t.Error("Django hash should be flagged for rehash")
	}
}

func TestDjangoMalformed(t *testing.T) {
	for _, h := range []string{
		"pbkdf2_sha256$notanumber$salt$aGFzaA==",
		"pbkdf2_sha256$1000$salt",
		"pbkdf2_sha256$1000$salt$!!!notbase64!!!",
	} {
		if VerifyPassword(h, "anything") {
			t.Errorf("malformed hash %q accepted", h)
		}
	}
}

func TestJWTRoundtrip(t *testing.T) {
	m := NewJWTManager("test-secret-at-least-16-chars", 15*time.Minute, 7*24*time.Hour)
	access, refresh, err := m.GeneratePair(42, "alice", true, false)
	if err != nil {
		t.Fatalf("GeneratePair: %v", err)
	}

	claims, err := m.Parse(access, TokenAccess)
	if err != nil {
		t.Fatalf("Parse access: %v", err)
	}
	if claims.UserID != 42 || claims.Username != "alice" || !claims.IsStaff || claims.IsSuperuser {
		t.Errorf("claims mismatch: %+v", claims)
	}

	// A refresh token must not be usable as an access token, and vice versa.
	if _, err := m.Parse(refresh, TokenAccess); err != ErrWrongType {
		t.Errorf("refresh accepted as access: %v", err)
	}
	if _, err := m.Parse(access, TokenRefresh); err != ErrWrongType {
		t.Errorf("access accepted as refresh: %v", err)
	}
}

func TestJWTRejectsTamperedAndExpired(t *testing.T) {
	m := NewJWTManager("test-secret-at-least-16-chars", 15*time.Minute, time.Hour)
	token, _ := m.Generate(1, "bob", false, false, TokenAccess)

	other := NewJWTManager("a-completely-different-secret", 15*time.Minute, time.Hour)
	if _, err := other.Parse(token, TokenAccess); err == nil {
		t.Error("token signed with another secret accepted")
	}

	expired := NewJWTManager("test-secret-at-least-16-chars", -time.Minute, time.Hour)
	stale, _ := expired.Generate(1, "bob", false, false, TokenAccess)
	if _, err := m.Parse(stale, TokenAccess); err == nil {
		t.Error("expired token accepted")
	}
}
