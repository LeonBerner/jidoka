package jobs

import (
	"errors"
	"strings"
)

const (
	idStart           = "j_"
	idDigits          = 16
	minIDPrefixDigits = 4
	branchStart       = "tsune/"
)

func BranchOf(id string) string { return branchStart + id }

// IDPrefix is the start of the ID of a job, or the whole ID.
type IDPrefix string

func ParseIDPrefix(text string) (IDPrefix, error) {
	digits, found := strings.CutPrefix(text, idStart)
	if !found || len(digits) < minIDPrefixDigits || strings.Trim(digits, "0123456789abcdef") != "" {
		return "", errors.New(`it must be "j_" and at least 4 characters from 0-9 and a-f`)
	}
	return IDPrefix(text), nil
}

// IDPrefixOf reads the name that a person gives a job: the start of its ID, with or without "j_",
// or its branch.
func IDPrefixOf(name string) (IDPrefix, error) {
	id := strings.TrimPrefix(name, branchStart)
	if !strings.HasPrefix(id, idStart) {
		id = idStart + id
	}
	return ParseIDPrefix(id)
}

func (p IDPrefix) IsWhole() bool { return len(p) >= len(idStart)+idDigits }

func (p IDPrefix) Matches(id string) bool { return strings.HasPrefix(id, string(p)) }
