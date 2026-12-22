package forge

import (
	"errors"
	"fmt"
	"slices"
)

const maxListReads = 3

var errListMoved = errors.New("the list moved between two pages")

// Pages is a list that a host serves by page number.
type Pages[T any] struct {
	Read func(page int) ([]T, error)
	// Ends reports whether a page is the last one.
	Ends func(items []T) bool
	// Max is the number of pages to read. Zero is no limit.
	Max int
	// Done ends the read at the first item that it reports. It can be nil.
	Done func(T) bool
	// ID names an item, and stays the same when someone edits the item. With no
	// ID, ReadPages does not check that the list stood still.
	ID func(T) string
}

// ReadPages returns the items of a list, and whether the list goes on past Max
// pages.
//
// An item that leaves a page already read moves every later item up. The first
// item of the next page is then on no page that the read gets. So ReadPages
// reads each page again after the page that follows it. If the page changed, the
// read starts again. A list that moves during each read is a Transient error.
func ReadPages[T any](pages Pages[T]) (items []T, more bool, err error) {
	for range maxListReads {
		items, more, err = readPagesOnce(pages)
		if !errors.Is(err, errListMoved) {
			return items, more, err
		}
	}
	return nil, false, Classify(Transient, fmt.Errorf("read %d times: %w", maxListReads, err))
}

func readPagesOnce[T any](pages Pages[T]) ([]T, bool, error) {
	var all, before []T
	for page := 1; ; page++ {
		items, err := pages.Read(page)
		if err != nil {
			return nil, false, err
		}
		// This comes before any return, because a move can also empty or
		// shorten the last page.
		if page > 1 && pages.ID != nil {
			again, err := pages.Read(page - 1)
			if err != nil {
				return nil, false, err
			}
			if !slices.EqualFunc(before, again, func(a, b T) bool { return pages.ID(a) == pages.ID(b) }) {
				return nil, false, errListMoved
			}
		}
		for _, item := range items {
			all = append(all, item)
			if pages.Done != nil && pages.Done(item) {
				return all, false, nil
			}
		}
		if pages.Ends(items) {
			return all, false, nil
		}
		if page == pages.Max {
			return all, true, nil
		}
		before = items
	}
}
