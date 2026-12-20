package metrics

import (
	"sync"
	"unicode"
)

// Other is the value a Bound gives in place of one it does not take.
const Other = "other"

// maxValueLength is the longest value a Bound takes. A name longer than this
// is not one an operator wrote to read on a chart.
const maxValueLength = 64

// Bound caps how many values a label takes, for a label whose values come
// from a factory file or a runner's report rather than from Jidoka's code. It
// takes the first values it is given, up to its limit, and gives Other for any
// value after those, so a mistake or a runner that lies cannot add series
// without end. A value that is empty, too long or holds anything but letters,
// digits and a few marks is Other too. A Bound is safe for concurrent use.
type Bound struct {
	limit int
	mu    sync.Mutex
	taken map[string]bool
}

// NewBound makes a Bound that takes limit values.
func NewBound(limit int) *Bound {
	return &Bound{limit: limit, taken: map[string]bool{}}
}

// Of is value, when the Bound takes it, and otherwise Other.
func (b *Bound) Of(value string) string {
	if !plain(value) {
		return Other
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.taken[value] {
		return value
	}
	if len(b.taken) >= b.limit {
		return Other
	}
	b.taken[value] = true
	return value
}

// plain says a value is one a chart can show as it is: up to maxValueLength
// letters, digits and the marks a name or a repository uses.
func plain(value string) bool {
	if value == "" || len(value) > maxValueLength || value == Other {
		return false
	}
	for _, r := range value {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' && r != '.' && r != '/' && r != ':' && r != '@' && r != '+' {
			return false
		}
	}
	return true
}
