package forge

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// movingList serves pages of two items. Before the read with a number in moves,
// it changes to the list there.
type movingList struct {
	items []string
	moves map[int][]string
	reads []int
}

func (l *movingList) read(page int) ([]string, bool, error) {
	l.reads = append(l.reads, page)
	if moved, ok := l.moves[len(l.reads)]; ok {
		l.items = moved
	}
	start := min((page-1)*2, len(l.items))
	items := l.items[start:min(start+2, len(l.items))]
	return items, len(items) < 2, nil
}

func (l *movingList) pages() Pages[string] {
	return Pages[string]{
		Read: l.read,
		ID:   func(item string) string { return strings.ToLower(item) },
	}
}

func TestReadPagesReturnsEveryItemThatStayed(t *testing.T) {
	list := []string{"a", "b", "c", "d", "e"}
	for _, test := range []struct {
		name  string
		items []string
		moves map[int][]string
		want  string
		reads []int
	}{
		{"one page", list[:1], nil, "a", []int{1}},
		{"a list that stands still", list, nil, "abcde", []int{1, 2, 1, 3, 2}},
		{"an item leaves before page 2", list, map[int][]string{2: {"b", "c", "d", "e"}}, "bcde", []int{1, 2, 1, 1, 2, 1, 3, 2}},
		{"an item leaves before page 3", list, map[int][]string{4: {"b", "c", "d", "e"}}, "bcde", []int{1, 2, 1, 3, 2, 1, 2, 1, 3, 2}},
		{"the last item moves up from a page of its own", list[:3], map[int][]string{2: {"b", "c"}}, "bc", []int{1, 2, 1, 1, 2, 1}},
		{"an item moves to the end", list, map[int][]string{2: {"b", "c", "d", "e", "a"}}, "bcdea", []int{1, 2, 1, 1, 2, 1, 3, 2}},
		{"an edit moves nothing", list[:3], map[int][]string{2: {"A", "b", "c"}}, "abc", []int{1, 2, 1}},
	} {
		t.Run(test.name, func(t *testing.T) {
			moving := &movingList{items: test.items, moves: test.moves}
			got, more, err := ReadPages(moving.pages())
			if err != nil || more || strings.Join(got, "") != test.want {
				t.Fatalf("read %q, more = %v, %v; want %q", got, more, err, test.want)
			}
			if !slices.Equal(moving.reads, test.reads) {
				t.Fatalf("read pages %d, want %d", moving.reads, test.reads)
			}
		})
	}
}

func TestReadPagesFailsWhenTheListMovesDuringEachRead(t *testing.T) {
	list := &movingList{items: []string{"a", "b", "c", "d", "e", "f"}, moves: map[int][]string{
		2: {"b", "c", "d", "e", "f"}, 5: {"c", "d", "e", "f"}, 8: {"d", "e", "f"},
	}}
	got, more, err := ReadPages(list.pages())
	if !IsTransient(err) || got != nil || more {
		t.Fatalf("read %q, more = %v, %v; want only a transient error", got, more, err)
	}
	if want := []int{1, 2, 1, 1, 2, 1, 1, 2, 1}; !slices.Equal(list.reads, want) {
		t.Fatalf("read pages %d, want %d", list.reads, want)
	}
}

func TestReadPagesStopsAtItsLimitAndAtTheItemThatEndsTheRead(t *testing.T) {
	list := &movingList{items: []string{"a", "b", "c", "d", "e"}}
	limited := list.pages()
	limited.Max = 2
	if got, more, err := ReadPages(limited); err != nil || !more || strings.Join(got, "") != "abcd" {
		t.Fatalf("read %q, more = %v, %v; want the first two pages and more", got, more, err)
	}
	ended := list.pages()
	ended.Done = func(item string) bool { return item == "c" }
	if got, more, err := ReadPages(ended); err != nil || more || strings.Join(got, "") != "abc" {
		t.Fatalf("read %q, more = %v, %v; want the items to c", got, more, err)
	}
	list.reads, list.moves = nil, map[int][]string{2: {"b", "c", "d", "e"}}
	if got, _, err := ReadPages(ended); err != nil || strings.Join(got, "") != "bc" {
		t.Fatalf("read %q, %v; want the items to c after the list moved", got, err)
	}
}

func TestReadPagesReturnsTheErrorOfAPage(t *testing.T) {
	down := errors.New("the host is down")
	list := &movingList{items: []string{"a", "b", "c"}}
	for failing := 1; failing <= 3; failing++ {
		list.reads = nil
		pages := list.pages()
		pages.Read = func(page int) ([]string, bool, error) {
			items, last, _ := list.read(page)
			if len(list.reads) == failing {
				return nil, false, down
			}
			return items, last, nil
		}
		if got, _, err := ReadPages(pages); !errors.Is(err, down) || got != nil {
			t.Fatalf("read %d failed: got %q, %v", failing, got, err)
		}
	}
}
