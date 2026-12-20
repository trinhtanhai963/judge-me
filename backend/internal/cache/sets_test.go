package cache

import (
	"context"
	"reflect"
	"testing"
)

func TestFakeStoreSets(t *testing.T) {
	ctx := context.Background()
	fs := NewFakeStore()

	if err := fs.SReplace(ctx, "tag:dp:problems", []string{"a", "b", "c"}, 0); err != nil {
		t.Fatalf("SReplace dp: %v", err)
	}
	if err := fs.SReplace(ctx, "tag:graph:problems", []string{"b", "c", "d"}, 0); err != nil {
		t.Fatalf("SReplace graph: %v", err)
	}

	inter, err := fs.SInter(ctx, "tag:dp:problems", "tag:graph:problems")
	if err != nil || !reflect.DeepEqual(inter, []string{"b", "c"}) {
		t.Fatalf("SInter got %v err=%v, want [b c]", inter, err)
	}

	union, err := fs.SUnion(ctx, "tag:dp:problems", "tag:graph:problems")
	if err != nil || !reflect.DeepEqual(union, []string{"a", "b", "c", "d"}) {
		t.Fatalf("SUnion got %v err=%v, want [a b c d]", union, err)
	}

	pick, err := fs.SRandMember(ctx, "tag:dp:problems")
	if err != nil || (pick != "a" && pick != "b" && pick != "c") {
		t.Fatalf("SRandMember got %q err=%v", pick, err)
	}

	if err := fs.SRem(ctx, "tag:dp:problems", "b"); err != nil {
		t.Fatalf("SRem: %v", err)
	}
	if n, _ := fs.SCard(ctx, "tag:dp:problems"); n != 2 {
		t.Fatalf("SCard after SRem got %d, want 2", n)
	}
}
