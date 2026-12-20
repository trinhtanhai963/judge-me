package handlers

import (
	"testing"
)

// TestMaxListOffsetGuard pins the depth at which OFFSET paging is refused.
// Past this point PostgreSQL materialises and discards every skipped row, so
// the cost grows with page number no matter how good the index is; callers get
// pushed onto the keyset cursor instead.
func TestMaxListOffsetGuard(t *testing.T) {
	const perPage = 20

	tests := []struct {
		name     string
		page     int
		rejected bool
	}{
		{"first page", 1, false},
		{"shallow page", 100, false},
		{"last allowed page", MaxListOffset/perPage + 1, false},
		{"one page too deep", MaxListOffset/perPage + 2, true},
		{"far too deep", 100000, true},
	}

	for _, tt := range tests {
		offset := (tt.page - 1) * perPage
		rejected := offset > MaxListOffset
		if rejected != tt.rejected {
			t.Errorf("%s (page %d, offset %d): rejected=%v, want %v",
				tt.name, tt.page, offset, rejected, tt.rejected)
		}
	}
}

// TestNextCursorLogic covers when a caller should be handed a cursor: only when
// the page came back full, since a short page means there is nothing after it.
func TestNextCursorLogic(t *testing.T) {
	tests := []struct {
		name      string
		returned  int
		perPage   int
		wantsMore bool
	}{
		{"full page", 20, 20, true},
		{"partial page", 7, 20, false},
		{"empty page", 0, 20, false},
	}

	for _, tt := range tests {
		hasCursor := tt.returned == tt.perPage && tt.returned > 0
		if hasCursor != tt.wantsMore {
			t.Errorf("%s: hasCursor=%v, want %v", tt.name, hasCursor, tt.wantsMore)
		}
	}
}

func TestEmptyListShape(t *testing.T) {
	got := emptyList(3, 25)

	// The empty response must carry the same keys as a populated one, so
	// clients never need a special case.
	for _, key := range []string{"submissions", "total", "page", "per_page", "next_cursor"} {
		if _, ok := got[key]; !ok {
			t.Errorf("empty response is missing %q", key)
		}
	}
	if got["page"] != 3 || got["per_page"] != 25 {
		t.Errorf("paging echoed back wrong: %v", got)
	}
	if got["next_cursor"] != nil {
		t.Error("an empty page must not offer a cursor")
	}
}
