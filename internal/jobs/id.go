package jobs

import "errors"

type IDPrefix string

var errNotWritten = errors.New("this rule is not written yet")

func BranchOf(string) string { return "" }

func ParseIDPrefix(string) (IDPrefix, error) { return "", errNotWritten }

func IDPrefixOf(string) (IDPrefix, error) { return "", errNotWritten }

func (p IDPrefix) IsWhole() bool { return false }

func (p IDPrefix) Matches(string) bool { return false }
