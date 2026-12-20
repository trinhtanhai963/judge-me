package cache

import (
	"context"
	"errors"
)

// ErrConsumeUnsupported is returned by GetDel when the Store implementation
// does not provide atomic ConsumeStore semantics.
var ErrConsumeUnsupported = errors.New("cache: atomic GetDel requires ConsumeStore")

// ConsumeStore is an optional extension of Store for atomic get-and-delete
// operations required by single-use security tokens (OAuth state, pending MFA
// tokens, WebAuthn challenges).
type ConsumeStore interface {
	GetDel(ctx context.Context, k string) (string, error)
}

var (
	_ ConsumeStore = (*Redis)(nil)
	_ ConsumeStore = (*FakeStore)(nil)
)

// GetDel atomically reads and deletes key k via Redis GETDEL.
func (r *Redis) GetDel(ctx context.Context, k string) (string, error) {
	return r.client.GetDel(ctx, key(k)).Result()
}

// GetDel atomically reads and deletes key k under FakeStore's mutex.
func (f *FakeStore) GetDel(_ context.Context, k string) (string, error) {
	if f.FailAll {
		return "", errFake
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.values[k]
	if !ok || f.now().After(e.expires) {
		f.Misses++
		delete(f.values, k)
		return "", errFake
	}
	delete(f.values, k)
	f.Hits++
	return e.value, nil
}

// GetDel atomically consumes key k from s. It fails closed with
// ErrConsumeUnsupported if s does not implement ConsumeStore so callers never
// fall back to a non-atomic Get+Del for single-use security tokens.
func GetDel(ctx context.Context, s Store, k string) (string, error) {
	if s == nil {
		return "", errFake
	}
	cs, ok := s.(ConsumeStore)
	if !ok {
		return "", ErrConsumeUnsupported
	}
	return cs.GetDel(ctx, k)
}
