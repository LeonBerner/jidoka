package metrics

import (
	"sync"
	"unicode"
)

const Other = "other"

const maxValueLength = 64

type Bound struct {
	limit int
	mu    sync.Mutex
	taken map[string]bool
}

func NewBound(limit int) *Bound {
	return &Bound{limit: limit, taken: map[string]bool{}}
}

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
