package bridge

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"vnoj-refresh/internal/cache"
)

func TestRuntimeMatrixRedisHashAndDuplicateProtection(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	fs := cache.NewFakeStore()
	now := time.Now().Unix()

	// Seed a remote judge row written by another API node via HashStore.
	remote := runtimeMatrixEntry{
		JudgeRuntimeRow: JudgeRuntimeRow{
			Name:          "remote-judge-1",
			Tier:          1,
			Disabled:      false,
			Executors:     map[string]string{"CPP20": "g++ 13", "PY3": "3.12"},
			ExecutorFlags: map[string]string{"CPP20": "-O2 -std=c++20"},
		},
		InstanceID: "0xabc",
		ExpiresAt:  now + 60,
	}
	raw, _ := json.Marshal(remote)
	_ = fs.HSet(context.Background(), runtimeMatrixHashKey, "remote-judge-1", string(raw), 120*time.Second)

	jl := NewJudgeList(logger)
	jl.SetRuntimeStore(fs, 60*time.Second)

	rows := jl.RuntimeMatrix()
	if len(rows) != 1 || rows[0].Name != "remote-judge-1" || rows[0].ExecutorFlags["CPP20"] != "-O2 -std=c++20" {
		t.Fatalf("expected remote judge with flags from Redis Hash, got %+v", rows)
	}

	// Disconnecting a different JudgeClient instance with the same name must NOT erase the replacement.
	oldDup := &JudgeClient{name: "remote-judge-1"}
	jl.deleteRuntimeForJudge(oldDup)
	if rows = jl.RuntimeMatrix(); len(rows) != 1 {
		t.Fatalf("expected replacement judge preserved when old duplicate disconnects, got %+v", rows)
	}

	// Expired entry must be omitted automatically.
	remote.ExpiresAt = now - 5
	raw, _ = json.Marshal(remote)
	_ = fs.HSet(context.Background(), runtimeMatrixHashKey, "remote-judge-1", string(raw), 120*time.Second)
	if rows = jl.RuntimeMatrix(); len(rows) != 0 {
		t.Fatalf("expected expired judge omitted, got %+v", rows)
	}

	// Redis failure must fall back cleanly without panicking.
	fs.FailAll = true
	if rows = jl.RuntimeMatrix(); len(rows) != 0 {
		t.Fatalf("expected empty fallback on Redis error, got %+v", rows)
	}
}
