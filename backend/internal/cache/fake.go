package cache

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

// FakeStore is an in-memory Store for tests. It implements a real sliding
// window so tests exercise the same semantics as the Lua script.
type FakeStore struct {
	mu      sync.Mutex
	values  map[string]fakeEntry
	windows map[string][]time.Time
	sets    map[string]map[string]struct{}
	hashes  map[string]map[string]string
	// FailAll makes every operation error, to prove callers survive a dead cache.
	FailAll bool
	// Now is injectable so window tests do not need to sleep.
	Now func() time.Time

	Hits, Misses int
}

type fakeEntry struct {
	value   string
	expires time.Time
}

func NewFakeStore() *FakeStore {
	return &FakeStore{
		values:  map[string]fakeEntry{},
		windows: map[string][]time.Time{},
		Now:     time.Now,
	}
}

var errFake = errors.New("cache: fake failure")

func (f *FakeStore) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

func (f *FakeStore) Get(_ context.Context, k string) (string, error) {
	if f.FailAll {
		return "", errFake
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.values[k]
	if !ok || f.now().After(e.expires) {
		f.Misses++
		delete(f.values, k)
		return "", errFake // stands in for redis.Nil
	}
	f.Hits++
	return e.value, nil
}

func (f *FakeStore) Set(_ context.Context, k, v string, ttl time.Duration) error {
	if f.FailAll {
		return errFake
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.values[k] = fakeEntry{value: v, expires: f.now().Add(ttl)}
	return nil
}

func (f *FakeStore) Del(_ context.Context, k string) error {
	if f.FailAll {
		return errFake
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.values, k)
	delete(f.sets, k)
	return nil
}

func (f *FakeStore) DelByPrefix(_ context.Context, prefix string) error {
	if f.FailAll {
		return errFake
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for k := range f.values {
		if strings.HasPrefix(k, prefix) {
			delete(f.values, k)
		}
	}
	for k := range f.sets {
		if strings.HasPrefix(k, prefix) {
			delete(f.sets, k)
		}
	}
	return nil
}

func (f *FakeStore) SlidingWindow(_ context.Context, k string, limit int64, window time.Duration) (bool, int64, error) {
	if f.FailAll {
		return false, 0, errFake
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	now := f.now()
	cutoff := now.Add(-window)
	kept := f.windows[k][:0]
	for _, t := range f.windows[k] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	f.windows[k] = kept

	if int64(len(kept)) >= limit {
		return false, int64(len(kept)), nil
	}
	f.windows[k] = append(f.windows[k], now)
	return true, int64(len(f.windows[k])), nil
}

// Len reports how many live values are cached, for assertions.
func (f *FakeStore) Len() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, e := range f.values {
		if !f.now().After(e.expires) {
			n++
		}
	}
	return n
}
