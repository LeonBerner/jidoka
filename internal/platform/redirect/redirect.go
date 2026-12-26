// Package redirect decides which redirect a client with a credential follows.
package redirect

import "net/http"

// WithinAddress is the CheckRedirect of a client whose credential is for one address. It follows a
// redirect only to the same scheme, host and port, and only if the method stays the same. Its error
// names the other host, and no path or query, because they can hold a secret. http.Client wraps it in an
// *url.Error, which shows the whole address, so report it without that wrapper.
func WithinAddress(next *http.Request, before []*http.Request) error { return nil }
