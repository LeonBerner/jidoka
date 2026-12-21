package forge

import (
	"errors"
	"strconv"
	"strings"
)

var ErrNoAccount = errors.New("the forge has no such account")

// ID never changes. The owner may change Login, and another account may take
// it later.
type Account struct {
	ID    string
	Login string
	Bot   bool
}

// ValidLogin reports whether login is safe to put in the path an adapter asks
// for.
func ValidLogin(login string) bool {
	return login != "" && login != "." && login != ".." && !strings.ContainsFunc(login, func(r rune) bool {
		return r <= ' ' || r == 0x7f || strings.ContainsRune(`/\?#%`, r)
	})
}

func ValidAccountID(id string) bool {
	number, err := strconv.ParseUint(id, 10, 63)
	return err == nil && number > 0 && strconv.FormatUint(number, 10) == id
}
