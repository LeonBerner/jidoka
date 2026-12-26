// Package redirect decides which redirect a client with a credential follows.
package redirect

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

const limit = 10

// ErrMethodChanges means that http.Client would send a write again as a read without its content.
var ErrMethodChanges = errors.New("it redirects in a way that turns a write into a read")

// WithinAddress is the CheckRedirect of a client whose credential is for one address. It follows a
// redirect only to the same scheme, host and port, and only if the method stays the same. Its error
// names the other host, and no path or query, because they can hold a secret. http.Client wraps it in an
// *url.Error, which shows the whole address, so report only its Cause.
func WithinAddress(next *http.Request, before []*http.Request) error {
	first := before[0]
	switch {
	case !sameAddress(first.URL, next.URL):
		return fmt.Errorf("it redirects to %s://%s, and a credential does not go to another address. If the service is now there, set that address", next.URL.Scheme, next.URL.Host)
	case next.Method != first.Method:
		return ErrMethodChanges
	case len(before) > limit:
		return fmt.Errorf("it redirects more than %d times", limit)
	}
	return nil
}

// Cause gives the reason of an error of http.Client. It leaves out the whole address of the request and of a
// redirect, because each can hold a secret.
func Cause(err error) error {
	if wrapper, ok := errors.AsType[*url.Error](err); ok {
		err = wrapper.Err
	}
	if strings.HasPrefix(err.Error(), "failed to parse Location header") {
		return errors.New("it redirects to an address that is not valid")
	}
	return err
}

func sameAddress(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && lower(a.Hostname()) == lower(b.Hostname()) && port(a) == port(b)
}

// lower changes ASCII letters only, because strings.EqualFold also takes some other letters for them.
func lower(host string) string {
	letters := []byte(host)
	for i, letter := range letters {
		if 'A' <= letter && letter <= 'Z' {
			letters[i] += 'a' - 'A'
		}
	}
	return string(letters)
}

func port(address *url.URL) string {
	return cmp.Or(address.Port(), map[string]string{"http": "80", "https": "443"}[address.Scheme])
}
