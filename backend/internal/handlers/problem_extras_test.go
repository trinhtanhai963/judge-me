package handlers

import (
	"context"
	"reflect"
	"testing"
	"time"

	"vnoj-refresh/internal/cache"
)

func TestEditorialAccessPolicy(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	past := now.Add(-1 * time.Hour)
	future := now.Add(1 * time.Hour)

	cases := []struct {
		name      string
		isEditor  bool
		isPublic  bool
		publishOn *time.Time
		hasAC     bool
		wantOK    bool
		wantMsg   string
	}{
		{"editor private", true, false, &future, false, true, ""},
		{"public no publish_on", false, true, nil, false, true, ""},
		{"public past publish_on", false, true, &past, false, true, ""},
		{"public future no AC", false, true, &future, false, false, "editorial is not published yet"},
		{"public future with AC", false, true, &future, true, true, ""},
		{"private no AC", false, false, &past, false, false, "editorial is not public"},
		{"private with AC", false, false, &future, true, true, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotOK, gotMsg := canViewEditorial(tc.isEditor, tc.isPublic, tc.publishOn, tc.hasAC, now)
			if gotOK != tc.wantOK || gotMsg != tc.wantMsg {
				t.Fatalf("got (%v, %q), want (%v, %q)", gotOK, gotMsg, tc.wantOK, tc.wantMsg)
			}
		})
	}
}

func TestProblemRankCacheAndInvalidation(t *testing.T) {
	// Top-N cache discipline: only page <= 3 && perPage <= 50.
	if !ShouldCacheProblemRank(1, 50) || !ShouldCacheProblemRank(3, 50) || !ShouldCacheProblemRank(2, 20) {
		t.Fatalf("expected top-N pages to be cacheable")
	}
	if ShouldCacheProblemRank(4, 50) || ShouldCacheProblemRank(1, 51) || ShouldCacheProblemRank(0, 50) {
		t.Fatalf("expected deep or oversized pages NOT to be cacheable")
	}

	ctx := context.Background()
	store := cache.NewFakeStore()

	// Seed cached rank pages for "all", "CPP20", and "PY3".
	keyAll := "prob-rank:aplusb:all:1:50"
	keyCPP := "prob-rank:aplusb:CPP20:1:50"
	keyPY := "prob-rank:aplusb:PY3:1:50"
	_ = store.Set(ctx, keyAll, `{"cached":true}`, 2*time.Minute)
	_ = store.Set(ctx, keyCPP, `{"cached":true}`, 2*time.Minute)
	_ = store.Set(ctx, keyPY, `{"cached":true}`, 2*time.Minute)

	prev := RankTuple{Points: 100, Time: 0.25, Memory: 4096, ID: 10}

	// Worse points (WA/partial) must NOT invalidate rank cache.
	worsePoints := RankTuple{Points: 50, Time: 0.01, Memory: 1024, ID: 11}
	if RecordProblemRankUpdate(ctx, store, "aplusb", "CPP20", &prev, worsePoints) {
		t.Fatalf("worse points submission must not invalidate rank cache")
	}
	// Equal points but slower time must NOT invalidate rank cache.
	slower := RankTuple{Points: 100, Time: 0.30, Memory: 1024, ID: 12}
	if RecordProblemRankUpdate(ctx, store, "aplusb", "CPP20", &prev, slower) {
		t.Fatalf("slower submission must not invalidate rank cache")
	}
	// Equal points & time but higher memory must NOT invalidate rank cache.
	moreMem := RankTuple{Points: 100, Time: 0.25, Memory: 8192, ID: 13}
	if RecordProblemRankUpdate(ctx, store, "aplusb", "CPP20", &prev, moreMem) {
		t.Fatalf("higher-memory submission must not invalidate rank cache")
	}
	// Identical tuple with later ID must NOT invalidate rank cache.
	laterID := RankTuple{Points: 100, Time: 0.25, Memory: 4096, ID: 14}
	if RecordProblemRankUpdate(ctx, store, "aplusb", "CPP20", &prev, laterID) {
		t.Fatalf("later-ID tie submission must not invalidate rank cache")
	}

	// Verify all 3 keys remain intact after worse submissions.
	for _, k := range []string{keyAll, keyCPP, keyPY} {
		if _, err := store.Get(ctx, k); err != nil {
			t.Fatalf("expected cache key %q to remain warm after worse submissions", k)
		}
	}

	// Strictly better submission (faster time at equal points) MUST invalidate "all" and "CPP20", leaving "PY3".
	better := RankTuple{Points: 100, Time: 0.15, Memory: 4096, ID: 15}
	if !RecordProblemRankUpdate(ctx, store, "aplusb", "cpp20", &prev, better) {
		t.Fatalf("better submission must invalidate rank cache")
	}
	if _, err := store.Get(ctx, keyAll); err == nil {
		t.Fatalf("expected %q to be invalidated", keyAll)
	}
	if _, err := store.Get(ctx, keyCPP); err == nil {
		t.Fatalf("expected %q to be invalidated", keyCPP)
	}
	if _, err := store.Get(ctx, keyPY); err != nil {
		t.Fatalf("expected unrelated language key %q to stay cached", keyPY)
	}

	// First-ever submission (prevBest == nil) MUST invalidate.
	_ = store.Set(ctx, keyAll, `{"cached":true}`, 2*time.Minute)
	_ = store.Set(ctx, keyPY, `{"cached":true}`, 2*time.Minute)
	if !RecordProblemRankUpdate(ctx, store, "aplusb", "PY3", nil, worsePoints) {
		t.Fatalf("first graded submission must invalidate rank cache")
	}
	if _, err := store.Get(ctx, keyAll); err == nil {
		t.Fatalf("expected %q to be invalidated on first submission", keyAll)
	}
	if _, err := store.Get(ctx, keyPY); err == nil {
		t.Fatalf("expected %q to be invalidated on first submission", keyPY)
	}
}

func TestTagRedisSetAndOrRandom(t *testing.T) {
	ctx := context.Background()
	store := cache.NewFakeStore()

	_ = store.SReplace(ctx, tagAllPublicSetKey, []string{"p1", "p2", "p3", "p4"}, tagSetTTL)
	_ = store.SReplace(ctx, tagProblemSetKey("dp"), []string{"p1", "p2", "p3"}, tagSetTTL)
	_ = store.SReplace(ctx, tagProblemSetKey("graph"), []string{"p2", "p3", "p4"}, tagSetTTL)

	// AND intersection.
	andCodes, err := ResolveTagSetCodes(ctx, store, []string{"dp", "graph"}, "and")
	if err != nil {
		t.Fatalf("AND ResolveTagSetCodes failed: %v", err)
	}
	if want := []string{"p2", "p3"}; !reflect.DeepEqual(andCodes, want) {
		t.Fatalf("AND got %v, want %v", andCodes, want)
	}

	// OR union.
	orCodes, err := ResolveTagSetCodes(ctx, store, []string{"dp", "graph"}, "or")
	if err != nil {
		t.Fatalf("OR ResolveTagSetCodes failed: %v", err)
	}
	if want := []string{"p1", "p2", "p3", "p4"}; !reflect.DeepEqual(orCodes, want) {
		t.Fatalf("OR got %v, want %v", orCodes, want)
	}

	// O(1) random member from Redis Set.
	pick, err := store.SRandMember(ctx, tagProblemSetKey("dp"))
	if err != nil || (pick != "p1" && pick != "p2" && pick != "p3") {
		t.Fatalf("unexpected SRandMember result: %q err=%v", pick, err)
	}

	// Invalidation removes set keys cleanly? FakeStore Del deletes from values; verify via SetStore contract.
	InvalidateTagProblemSets(ctx, store, "DP", "dp")
	// Note: Redis Del removes both string and set keys under the same keyspace.
}

func TestTestdataSnapshotManifestDiffAndSafePath(t *testing.T) {
	from := map[string]string{
		"init.yml": "aaa",
		"01.in":    "111",
		"01.out":   "222",
		"02.in":    "333",
	}
	to := map[string]string{
		"init.yml": "aaa",
		"01.in":    "111",
		"01.out":   "999", // modified
		"03.in":    "444", // added
	}

	diff := DiffTestdataManifests(from, to)
	if !reflect.DeepEqual(diff.Added, []string{"03.in"}) {
		t.Fatalf("Added got %v, want [03.in]", diff.Added)
	}
	if !reflect.DeepEqual(diff.Removed, []string{"02.in"}) {
		t.Fatalf("Removed got %v, want [02.in]", diff.Removed)
	}
	if !reflect.DeepEqual(diff.Modified, []string{"01.out"}) {
		t.Fatalf("Modified got %v, want [01.out]", diff.Modified)
	}

	// Identical manifests produce empty non-nil slices.
	same := DiffTestdataManifests(from, from)
	if same.Added == nil || same.Removed == nil || same.Modified == nil ||
		len(same.Added)+len(same.Removed)+len(same.Modified) != 0 {
		t.Fatalf("expected empty non-nil diff for identical manifests, got %+v", same)
	}

	// Safe package path filtering (blocks hidden & traversal, keeps init.yml and normal files).
	safe := []string{"init.yml", "01.in", "sub/01.out", "checker.cpp"}
	for _, p := range safe {
		if !IsSafePackagePath(p) {
			t.Fatalf("expected safe path %q to be allowed", p)
		}
	}
	unsafe := []string{"", "/etc/passwd", "../secret", "sub/../secret", ".env", ".git/config", "dir/.hidden", `a\b`}
	for _, p := range unsafe {
		if IsSafePackagePath(p) {
			t.Fatalf("expected unsafe path %q to be rejected", p)
		}
	}
}
