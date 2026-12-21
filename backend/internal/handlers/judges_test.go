package handlers

import (
	"reflect"
	"strings"
	"testing"
)

func TestBuildJudgeNames(t *testing.T) {
	t.Run("single worker", func(t *testing.T) {
		got, err := buildJudgeNames("hgoj", 1)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := []string{"hgoj"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("three workers", func(t *testing.T) {
		got, err := buildJudgeNames("hgoj", 3)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := []string{"hgoj-1", "hgoj-2", "hgoj-3"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("invalid worker counts", func(t *testing.T) {
		for _, w := range []int{0, -1, 33} {
			if _, err := buildJudgeNames("hgoj", w); err == nil {
				t.Fatalf("expected error for workers=%d", w)
			}
		}
	})

	t.Run("invalid characters", func(t *testing.T) {
		if _, err := buildJudgeNames("bad name!", 1); err == nil {
			t.Fatal("expected error for invalid characters (single)")
		}
		if _, err := buildJudgeNames("bad name!", 3); err == nil {
			t.Fatal("expected error for invalid characters (multi)")
		}
	})

	t.Run("overflow past 50 chars", func(t *testing.T) {
		base := strings.Repeat("a", 49)
		if _, err := buildJudgeNames(base, 1); err != nil {
			t.Fatalf("expected single 49-char name to succeed, got %v", err)
		}
		if _, err := buildJudgeNames(base, 2); err == nil {
			t.Fatal("expected error when generated name exceeds 50 chars")
		}
		base48 := strings.Repeat("a", 48)
		if _, err := buildJudgeNames(base48, 10); err == nil {
			t.Fatal("expected error when generated -10 name exceeds 50 chars")
		}
	})
}
