package cache

import (
	"context"
	"time"
)

// HashStore is an optional extension of Store for atomic per-field Redis Hash
// operations (used by multi-instance Runtime Matrix heartbeats without RMW races).
type HashStore interface {
	HSet(ctx context.Context, k, field, val string, ttl time.Duration) error
	HDel(ctx context.Context, k, field string) error
	HGetAll(ctx context.Context, k string) (map[string]string, error)
}

var (
	_ HashStore = (*Redis)(nil)
	_ HashStore = (*FakeStore)(nil)
)

func (r *Redis) HSet(ctx context.Context, k, field, val string, ttl time.Duration) error {
	rk := key(k)
	pipe := r.client.TxPipeline()
	pipe.HSet(ctx, rk, field, val)
	if ttl > 0 {
		pipe.Expire(ctx, rk, ttl)
	}
	_, err := pipe.Exec(ctx)
	return err
}

func (r *Redis) HDel(ctx context.Context, k, field string) error {
	return r.client.HDel(ctx, key(k), field).Err()
}

func (r *Redis) HGetAll(ctx context.Context, k string) (map[string]string, error) {
	return r.client.HGetAll(ctx, key(k)).Result()
}

func (f *FakeStore) HSet(_ context.Context, k, field, val string, _ time.Duration) error {
	if f.FailAll {
		return errFake
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hashes == nil {
		f.hashes = make(map[string]map[string]string)
	}
	m, ok := f.hashes[k]
	if !ok {
		m = make(map[string]string)
		f.hashes[k] = m
	}
	m[field] = val
	return nil
}

func (f *FakeStore) HDel(_ context.Context, k, field string) error {
	if f.FailAll {
		return errFake
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hashes != nil {
		delete(f.hashes[k], field)
	}
	return nil
}

func (f *FakeStore) HGetAll(_ context.Context, k string) (map[string]string, error) {
	if f.FailAll {
		return nil, errFake
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]string)
	for field, val := range f.hashes[k] {
		out[field] = val
	}
	return out, nil
}
