package jobstore

import (
	"testing"
	"time"
)

// A label keeps the zero time until it is seen under another name, which it
// took when it was seen so. Each scope keeps its own labels.
func TestSeeLabelsTellsWhenALabelTookItsName(t *testing.T) {
	store := openStore(t)
	first := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	renamed := first.Add(time.Hour)
	see := func(scope string, names map[string]string, now time.Time) map[string]time.Time {
		t.Helper()
		namedAt, err := store.SeeLabels(t.Context(), scope, names, now)
		if err != nil {
			t.Fatal(err)
		}
		return namedAt
	}

	if got := see("forgejo:a", map[string]string{"1": "jidoka", "2": "bug"}, first); !got["1"].IsZero() || !got["2"].IsZero() {
		t.Fatalf("labels seen first = %v", got)
	}
	got := see("forgejo:a", map[string]string{"1": "retired", "2": "jidoka", "3": "new"}, renamed)
	if !got["1"].Equal(renamed) || !got["2"].Equal(renamed) || !got["3"].IsZero() {
		t.Fatalf("after renames = %v", got)
	}
	if got := see("forgejo:a", map[string]string{"2": "jidoka"}, renamed.Add(time.Hour)); !got["2"].Equal(renamed) {
		t.Fatalf("a name kept = %v", got)
	}
	if got := see("forgejo:b", map[string]string{"2": "something else"}, renamed); !got["2"].IsZero() {
		t.Fatalf("another scope = %v", got)
	}
}
