package forge

import (
	"context"
	"errors"
)

// ErrorKind says what a forge failure means for the caller. The adapter
// decides it, so nothing else reads a host's error text.
type ErrorKind string

const (
	// NotFound means the repository, issue or pull request does not exist,
	// or is hidden from Jidoka. It is also Permanent.
	NotFound ErrorKind = "not_found"
	// RateLimited means the host asked Jidoka to slow down. It is also
	// Transient.
	RateLimited ErrorKind = "rate_limited"
	// Transient means a retry may succeed: a timeout, a network failure, a
	// host outage or an expired credential.
	Transient ErrorKind = "transient"
	// Permanent means the host refused the request and will refuse it again.
	Permanent ErrorKind = "permanent"
	// Conflict means the host refused because the branch conflicts with its
	// base.
	Conflict ErrorKind = "conflict"
)

// Error is a forge failure the adapter classified. Its message is the
// adapter's, unchanged.
type Error struct {
	Kind ErrorKind
	Err  error
}

func (e *Error) Error() string { return e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

// Classify wraps err with kind, keeping its message. A nil err stays nil.
func Classify(kind ErrorKind, err error) error {
	if err == nil {
		return nil
	}
	return &Error{Kind: kind, Err: err}
}

// KindOf is the kind an adapter gave err, or "" when it gave none.
func KindOf(err error) ErrorKind {
	var failure *Error
	if errors.As(err, &failure) {
		return failure.Kind
	}
	return ""
}

// IsNotFound reports whether the thing asked for does not exist.
func IsNotFound(err error) bool { return KindOf(err) == NotFound }

// IsRateLimited reports whether the host is rate limiting Jidoka.
func IsRateLimited(err error) bool { return KindOf(err) == RateLimited }

// IsTransient reports whether err may succeed on retry: a classified
// transient failure or rate limit, or a cancelled or expired context.
func IsTransient(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	kind := KindOf(err)
	return kind == Transient || kind == RateLimited
}

// IsPermanent reports whether the host refused err for good, so retrying is
// pointless.
func IsPermanent(err error) bool {
	kind := KindOf(err)
	return kind == Permanent || kind == NotFound
}

// IsConflict reports whether the host refused because of a merge conflict.
func IsConflict(err error) bool { return KindOf(err) == Conflict }
