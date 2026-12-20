package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"vnoj-refresh/internal/cache"
)

var ErrSessionNotFound = errors.New("auth: session not found")

// SessionData is what we keep server-side per logged-in browser.
type SessionData struct {
	UserID      int32     `json:"user_id"`
	Username    string    `json:"username"`
	IsStaff     bool      `json:"is_staff"`
	IsSuperuser bool      `json:"is_superuser"`
	CreatedAt   time.Time `json:"created_at"`
}

type SessionStore struct {
	redis *cache.Redis
	ttl   time.Duration
}

func NewSessionStore(r *cache.Redis, ttl time.Duration) *SessionStore {
	return &SessionStore{redis: r, ttl: ttl}
}

func (s *SessionStore) TTL() time.Duration { return s.ttl }

// Create stores a new session and returns its opaque ID.
func (s *SessionStore) Create(ctx context.Context, data SessionData) (string, error) {
	id, err := newSessionID()
	if err != nil {
		return "", err
	}
	data.CreatedAt = time.Now()
	payload, err := json.Marshal(data)
	if err != nil {
		return "", err
	}
	if err := s.redis.Set(ctx, sessionKey(id), string(payload), s.ttl); err != nil {
		return "", err
	}
	return id, nil
}

func (s *SessionStore) Get(ctx context.Context, id string) (*SessionData, error) {
	if id == "" {
		return nil, ErrSessionNotFound
	}
	raw, err := s.redis.Get(ctx, sessionKey(id))
	if err != nil {
		if cache.IsNil(err) {
			return nil, ErrSessionNotFound
		}
		return nil, err
	}
	var data SessionData
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return nil, err
	}
	return &data, nil
}

func (s *SessionStore) Destroy(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	return s.redis.Del(ctx, sessionKey(id))
}

// Touch slides the expiry forward on activity.
func (s *SessionStore) Touch(ctx context.Context, id string) error {
	return s.redis.Expire(ctx, sessionKey(id), s.ttl)
}

func sessionKey(id string) string { return "session:" + id }

func newSessionID() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
