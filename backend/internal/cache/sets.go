package cache

import (
	"context"
	"math/rand"
	"sort"
	"time"
)

// SetStore is an optional extension of Store for Redis Set operations used by
// tag filtering (SINTER/SUNION) and O(1) random problem selection (SRANDMEMBER).
type SetStore interface {
	SReplace(ctx context.Context, k string, members []string, ttl time.Duration) error
	SAdd(ctx context.Context, k string, members ...string) error
	SRem(ctx context.Context, k string, members ...string) error
	SRandMember(ctx context.Context, k string) (string, error)
	SInter(ctx context.Context, keys ...string) ([]string, error)
	SUnion(ctx context.Context, keys ...string) ([]string, error)
	SCard(ctx context.Context, k string) (int64, error)
	SMembers(ctx context.Context, k string) ([]string, error)
}

var (
	_ SetStore = (*Redis)(nil)
	_ SetStore = (*FakeStore)(nil)
)

func (r *Redis) SReplace(ctx context.Context, k string, members []string, ttl time.Duration) error {
	rk := key(k)
	pipe := r.client.TxPipeline()
	pipe.Del(ctx, rk)
	if len(members) > 0 {
		args := make([]any, len(members))
		for i, m := range members {
			args[i] = m
		}
		pipe.SAdd(ctx, rk, args...)
		if ttl > 0 {
			pipe.Expire(ctx, rk, ttl)
		}
	}
	_, err := pipe.Exec(ctx)
	return err
}

func (r *Redis) SAdd(ctx context.Context, k string, members ...string) error {
	if len(members) == 0 {
		return nil
	}
	args := make([]any, len(members))
	for i, m := range members {
		args[i] = m
	}
	return r.client.SAdd(ctx, key(k), args...).Err()
}

func (r *Redis) SRem(ctx context.Context, k string, members ...string) error {
	if len(members) == 0 {
		return nil
	}
	args := make([]any, len(members))
	for i, m := range members {
		args[i] = m
	}
	return r.client.SRem(ctx, key(k), args...).Err()
}

func (r *Redis) SRandMember(ctx context.Context, k string) (string, error) {
	return r.client.SRandMember(ctx, key(k)).Result()
}

func (r *Redis) SInter(ctx context.Context, keys ...string) ([]string, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	rkeys := make([]string, len(keys))
	for i, k := range keys {
		rkeys[i] = key(k)
	}
	return r.client.SInter(ctx, rkeys...).Result()
}

func (r *Redis) SUnion(ctx context.Context, keys ...string) ([]string, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	rkeys := make([]string, len(keys))
	for i, k := range keys {
		rkeys[i] = key(k)
	}
	return r.client.SUnion(ctx, rkeys...).Result()
}

func (r *Redis) SCard(ctx context.Context, k string) (int64, error) {
	return r.client.SCard(ctx, key(k)).Result()
}

func (r *Redis) SMembers(ctx context.Context, k string) ([]string, error) {
	return r.client.SMembers(ctx, key(k)).Result()
}

// FakeStore SetStore implementation for offline unit tests.
func (f *FakeStore) ensureSetsLocked() {
	if f.sets == nil {
		f.sets = make(map[string]map[string]struct{})
	}
}

func (f *FakeStore) SReplace(_ context.Context, k string, members []string, _ time.Duration) error {
	if f.FailAll {
		return errFake
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureSetsLocked()
	s := make(map[string]struct{}, len(members))
	for _, m := range members {
		s[m] = struct{}{}
	}
	f.sets[k] = s
	return nil
}

func (f *FakeStore) SAdd(_ context.Context, k string, members ...string) error {
	if f.FailAll {
		return errFake
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureSetsLocked()
	s, ok := f.sets[k]
	if !ok {
		s = make(map[string]struct{})
		f.sets[k] = s
	}
	for _, m := range members {
		s[m] = struct{}{}
	}
	return nil
}

func (f *FakeStore) SRem(_ context.Context, k string, members ...string) error {
	if f.FailAll {
		return errFake
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sets == nil {
		return nil
	}
	s := f.sets[k]
	for _, m := range members {
		delete(s, m)
	}
	return nil
}

func (f *FakeStore) SRandMember(_ context.Context, k string) (string, error) {
	if f.FailAll {
		return "", errFake
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sets == nil || len(f.sets[k]) == 0 {
		return "", errFake
	}
	s := f.sets[k]
	target := rand.Intn(len(s))
	i := 0
	for m := range s {
		if i == target {
			return m, nil
		}
		i++
	}
	return "", errFake
}

func (f *FakeStore) SInter(_ context.Context, keys ...string) ([]string, error) {
	if f.FailAll {
		return nil, errFake
	}
	if len(keys) == 0 {
		return nil, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sets == nil {
		return nil, nil
	}
	first, ok := f.sets[keys[0]]
	if !ok || len(first) == 0 {
		return nil, nil
	}
	var out []string
	for m := range first {
		keep := true
		for _, k := range keys[1:] {
			if _, exists := f.sets[k][m]; !exists {
				keep = false
				break
			}
		}
		if keep {
			out = append(out, m)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (f *FakeStore) SUnion(_ context.Context, keys ...string) ([]string, error) {
	if f.FailAll {
		return nil, errFake
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sets == nil {
		return nil, nil
	}
	seen := make(map[string]struct{})
	for _, k := range keys {
		for m := range f.sets[k] {
			seen[m] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for m := range seen {
		out = append(out, m)
	}
	sort.Strings(out)
	return out, nil
}

func (f *FakeStore) SCard(_ context.Context, k string) (int64, error) {
	if f.FailAll {
		return 0, errFake
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sets == nil {
		return 0, nil
	}
	return int64(len(f.sets[k])), nil
}

func (f *FakeStore) SMembers(_ context.Context, k string) ([]string, error) {
	if f.FailAll {
		return nil, errFake
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sets == nil {
		return nil, nil
	}
	out := make([]string, 0, len(f.sets[k]))
	for m := range f.sets[k] {
		out = append(out, m)
	}
	sort.Strings(out)
	return out, nil
}
