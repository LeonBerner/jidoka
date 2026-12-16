package forge

import (
	"errors"
	"strconv"
	"strings"
)

// ErrNoAccount means the forge has no such account.
var ErrNoAccount = errors.New("the forge has no such account")

// Account is an account on a forge. ID never changes; Login is the
// name the account has now, which its owner may change and someone else may
// take later.
type Account struct {
	// ID is empty for an account of the forge's own, which no one can look up.
	ID    string
	Login string
	// Bot means a program works as the account, as the forge tells it.
	Bot bool
}

// ValidLogin reports whether login can name an account: it is not empty and
// holds nothing that would change the path an adapter asks for. A login that
// is not valid names no account.
func ValidLogin(login string) bool {
	return login != "" && login != "." && login != ".." && !strings.ContainsFunc(login, func(r rune) bool {
		return r <= ' ' || r == 0x7f || strings.ContainsRune(`/\?#%`, r)
	})
}

// ValidAccountID reports whether id can be an account's ID: a positive
// decimal number, written without leading zeros, as every forge writes it.
func ValidAccountID(id string) bool {
	number, err := strconv.ParseUint(id, 10, 63)
	return err == nil && number > 0 && strconv.FormatUint(number, 10) == id
}
