package cache

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type nonConsumeStore struct{ Store }

func TestGetDelConcurrentSingleWinner(t *testing.T) {
	ctx := context.Background()
	s := NewFakeStore()
	if err := s.Set(ctx, "oauth-state:abc", "payload", time.Minute); err != nil {
		t.Fatal(err)
	}

	const workers = 64
	start := make(chan struct{})
	var wg sync.WaitGroup
	var winners atomic.Int32
	var gotVal atomic.Value

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			v, err := GetDel(ctx, s, "oauth-state:abc")
			if err == nil {
				winners.Add(1)
				gotVal.Store(v)
			}
		}()
	}
	close(start)
	wg.Wait()

	if winners.Load() != 1 {
		t.Fatalf("expected exactly 1 winner from concurrent GetDel, got %d", winners.Load())
	}
	if v, _ := gotVal.Load().(string); v != "payload" {
		t.Fatalf("unexpected consumed value: %q", v)
	}
	if _, err := GetDel(ctx, s, "oauth-state:abc"); err == nil {
		t.Fatalf("expected error on subsequent GetDel")
	}
}

func TestGetDelExpiredAndUnsupported(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	s := NewFakeStore()
	s.Now = func() time.Time { return now }

	if err := s.Set(ctx, "k", "v", time.Second); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Second)
	if _, err := GetDel(ctx, s, "k"); err == nil {
		t.Fatalf("expected expired key GetDel to fail")
	}

	if _, err := GetDel(ctx, &nonConsumeStore{Store: s}, "k"); !errors.Is(err, ErrConsumeUnsupported) {
		t.Fatalf("expected ErrConsumeUnsupported, got %v", err)
	}
	if _, err := GetDel(ctx, nil, "k"); err == nil {
		t.Fatalf("expected error on nil store")
	}
}
