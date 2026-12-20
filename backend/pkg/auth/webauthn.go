package auth

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// WebAuthnConfig holds the WebAuthn relying party configuration.
type WebAuthnConfig struct {
	RPDisplayName string
	RPID          string
	RPOrigins     []string
}

// WebAuthnCredentialRecord represents a persisted credential loaded for a user.
type WebAuthnCredentialRecord struct {
	CredentialID []byte
	PublicKey    []byte
	SignCount    uint32
}

// WebAuthnCredentialLoader loads a user's registered WebAuthn credentials.
type WebAuthnCredentialLoader func(ctx context.Context, userID int32) ([]WebAuthnCredentialRecord, error)

// WebAuthnService implements FIDO2/WebAuthn registration and assertion ceremonies
// using github.com/go-webauthn/webauthn.
type WebAuthnService struct {
	wa     *webauthn.WebAuthn
	loader WebAuthnCredentialLoader
}

// NewWebAuthnService validates cfg and initializes a WebAuthnService.
func NewWebAuthnService(cfg WebAuthnConfig, loader WebAuthnCredentialLoader) (*WebAuthnService, error) {
	if cfg.RPID == "" {
		return nil, errors.New("webauthn RPID is required")
	}
	if len(cfg.RPOrigins) == 0 {
		return nil, errors.New("webauthn RPOrigins must contain at least one origin")
	}
	displayName := cfg.RPDisplayName
	if displayName == "" {
		displayName = "VNOJ"
	}
	wa, err := webauthn.New(&webauthn.Config{
		RPDisplayName: displayName,
		RPID:          cfg.RPID,
		RPOrigins:     cfg.RPOrigins,
	})
	if err != nil {
		return nil, fmt.Errorf("init webauthn: %w", err)
	}
	return &WebAuthnService{
		wa:     wa,
		loader: loader,
	}, nil
}

type webauthnUser struct {
	id          []byte
	name        string
	credentials []webauthn.Credential
}

func newWebAuthnUser(userID int32, username string, records []WebAuthnCredentialRecord) webauthnUser {
	id := make([]byte, 8)
	binary.BigEndian.PutUint64(id, uint64(userID))
	name := username
	if name == "" {
		name = fmt.Sprintf("user-%d", userID)
	}
	creds := make([]webauthn.Credential, 0, len(records))
	for _, r := range records {
		creds = append(creds, webauthn.Credential{
			ID:        r.CredentialID,
			PublicKey: r.PublicKey,
			Authenticator: webauthn.Authenticator{
				SignCount: r.SignCount,
			},
		})
	}
	return webauthnUser{
		id:          id,
		name:        name,
		credentials: creds,
	}
}

func (u webauthnUser) WebAuthnID() []byte                         { return u.id }
func (u webauthnUser) WebAuthnName() string                       { return u.name }
func (u webauthnUser) WebAuthnDisplayName() string                { return u.name }
func (u webauthnUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

// BeginRegistration starts a WebAuthn registration ceremony and returns JSON-encoded
// options plus serialized SessionData to store server-side.
func (s *WebAuthnService) BeginRegistration(ctx context.Context, userID int32, username string) (any, []byte, error) {
	var records []WebAuthnCredentialRecord
	var opts []webauthn.RegistrationOption
	if s.loader != nil {
		var err error
		records, err = s.loader(ctx, userID)
		if err != nil {
			return nil, nil, fmt.Errorf("load webauthn credentials: %w", err)
		}
		if len(records) > 0 {
			exclude := make([]protocol.CredentialDescriptor, 0, len(records))
			for _, r := range records {
				exclude = append(exclude, protocol.CredentialDescriptor{
					Type:         protocol.PublicKeyCredentialType,
					CredentialID: r.CredentialID,
				})
			}
			opts = append(opts, webauthn.WithExclusions(exclude))
		}
	}
	u := newWebAuthnUser(userID, username, records)
	creation, session, err := s.wa.BeginRegistration(u, opts...)
	if err != nil {
		return nil, nil, err
	}
	sessionBytes, err := json.Marshal(session)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal webauthn session: %w", err)
	}
	return creation, sessionBytes, nil
}

// FinishRegistration validates the client's attestation response against sessionData
// and returns the verified credential ID, COSE public key, and sign count.
func (s *WebAuthnService) FinishRegistration(ctx context.Context, userID int32, sessionData []byte, body []byte) ([]byte, []byte, int32, error) {
	var session webauthn.SessionData
	if err := json.Unmarshal(sessionData, &session); err != nil {
		return nil, nil, 0, fmt.Errorf("invalid webauthn session data: %w", err)
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(body)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("parse webauthn registration response: %w", err)
	}
	u := newWebAuthnUser(userID, "", nil)
	cred, err := s.wa.CreateCredential(u, session, parsed)
	if err != nil {
		return nil, nil, 0, err
	}
	return cred.ID, cred.PublicKey, int32(cred.Authenticator.SignCount), nil
}

// BeginAssertion starts a WebAuthn assertion (login/2FA) ceremony for userID.
func (s *WebAuthnService) BeginAssertion(ctx context.Context, userID int32, username string) (any, []byte, error) {
	if s.loader == nil {
		return nil, nil, errors.New("webauthn credential loader not configured")
	}
	records, err := s.loader(ctx, userID)
	if err != nil {
		return nil, nil, fmt.Errorf("load webauthn credentials: %w", err)
	}
	if len(records) == 0 {
		return nil, nil, errors.New("no webauthn credentials registered for user")
	}
	u := newWebAuthnUser(userID, username, records)
	assertion, session, err := s.wa.BeginLogin(u)
	if err != nil {
		return nil, nil, err
	}
	sessionBytes, err := json.Marshal(session)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal webauthn session: %w", err)
	}
	return assertion, sessionBytes, nil
}

// FinishAssertion validates an assertion response against sessionData and the user's
// stored credentials, rejecting cloned authenticators.
func (s *WebAuthnService) FinishAssertion(ctx context.Context, userID int32, sessionData []byte, body []byte) ([]byte, int32, error) {
	var session webauthn.SessionData
	if err := json.Unmarshal(sessionData, &session); err != nil {
		return nil, 0, fmt.Errorf("invalid webauthn session data: %w", err)
	}
	if s.loader == nil {
		return nil, 0, errors.New("webauthn credential loader not configured")
	}
	records, err := s.loader(ctx, userID)
	if err != nil {
		return nil, 0, fmt.Errorf("load webauthn credentials: %w", err)
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(body)
	if err != nil {
		return nil, 0, fmt.Errorf("parse webauthn assertion response: %w", err)
	}
	u := newWebAuthnUser(userID, "", records)
	cred, err := s.wa.ValidateLogin(u, session, parsed)
	if err != nil {
		return nil, 0, err
	}
	if cred.Authenticator.CloneWarning {
		return nil, 0, errors.New("webauthn authenticator clone warning detected")
	}
	return cred.ID, int32(cred.Authenticator.SignCount), nil
}
