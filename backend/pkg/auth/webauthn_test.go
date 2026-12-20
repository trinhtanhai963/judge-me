package auth

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

func TestNewWebAuthnServiceValidation(t *testing.T) {
	if _, err := NewWebAuthnService(WebAuthnConfig{RPOrigins: []string{"http://localhost:3000"}}, nil); err == nil {
		t.Fatal("expected error when RPID is empty")
	}
	if _, err := NewWebAuthnService(WebAuthnConfig{RPID: "localhost"}, nil); err == nil {
		t.Fatal("expected error when RPOrigins is empty")
	}
	svc, err := NewWebAuthnService(WebAuthnConfig{
		RPID:      "localhost",
		RPOrigins: []string{"http://localhost:3000"},
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if svc == nil {
		t.Fatal("expected non-nil service")
	}
}

func TestWebAuthnBeginRegistrationExclusionsAndInvalidFinish(t *testing.T) {
	existingID := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	svc, err := NewWebAuthnService(WebAuthnConfig{
		RPID:          "localhost",
		RPDisplayName: "VNOJ Test",
		RPOrigins:     []string{"http://localhost:3000"},
	}, func(ctx context.Context, userID int32) ([]WebAuthnCredentialRecord, error) {
		return []WebAuthnCredentialRecord{
			{CredentialID: existingID, PublicKey: []byte{9, 9}, SignCount: 2},
		}, nil
	})
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}

	opts, sessionBytes, err := svc.BeginRegistration(context.Background(), 42, "alice")
	if err != nil {
		t.Fatalf("BeginRegistration failed: %v", err)
	}
	creation, ok := opts.(*protocol.CredentialCreation)
	if !ok || creation == nil {
		t.Fatalf("expected *protocol.CredentialCreation, got %T", opts)
	}
	if len(creation.Response.CredentialExcludeList) != 1 {
		t.Fatalf("expected 1 excluded credential, got %d", len(creation.Response.CredentialExcludeList))
	}
	var session webauthn.SessionData
	if err := json.Unmarshal(sessionBytes, &session); err != nil {
		t.Fatalf("invalid session JSON: %v", err)
	}
	if session.Challenge == "" {
		t.Fatal("expected non-empty challenge in session data")
	}

	if _, _, _, err := svc.FinishRegistration(context.Background(), 42, sessionBytes, []byte("{bad")); err == nil {
		t.Fatal("expected error for malformed registration JSON")
	}
	if _, _, _, err := svc.FinishRegistration(context.Background(), 42, sessionBytes, []byte(`{"id":"AA","rawId":"AA","type":"public-key","response":{}}`)); err == nil {
		t.Fatal("expected error for invalid attestation payload")
	}
}

func TestWebAuthnAssertionLifecycle(t *testing.T) {
	emptySvc, err := NewWebAuthnService(WebAuthnConfig{
		RPID:      "localhost",
		RPOrigins: []string{"http://localhost:3000"},
	}, func(ctx context.Context, userID int32) ([]WebAuthnCredentialRecord, error) {
		return nil, nil
	})
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}
	if _, _, err := emptySvc.BeginAssertion(context.Background(), 42, "alice"); err == nil {
		t.Fatal("expected error when user has no credentials")
	}

	credID := []byte{10, 11, 12, 13}
	svc, err := NewWebAuthnService(WebAuthnConfig{
		RPID:      "localhost",
		RPOrigins: []string{"http://localhost:3000"},
	}, func(ctx context.Context, userID int32) ([]WebAuthnCredentialRecord, error) {
		return []WebAuthnCredentialRecord{
			{CredentialID: credID, PublicKey: []byte{1, 2, 3}, SignCount: 1},
		}, nil
	})
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}

	opts, sessionBytes, err := svc.BeginAssertion(context.Background(), 42, "alice")
	if err != nil {
		t.Fatalf("BeginAssertion failed: %v", err)
	}
	assertion, ok := opts.(*protocol.CredentialAssertion)
	if !ok || assertion == nil {
		t.Fatalf("expected *protocol.CredentialAssertion, got %T", opts)
	}
	if len(assertion.Response.AllowedCredentials) != 1 {
		t.Fatalf("expected 1 allowed credential, got %d", len(assertion.Response.AllowedCredentials))
	}

	if _, _, err := svc.FinishAssertion(context.Background(), 42, sessionBytes, []byte(`{invalid`)); err == nil {
		t.Fatal("expected error for malformed assertion JSON")
	}
}
