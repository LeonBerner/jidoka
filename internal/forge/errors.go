package forge

import (
	"context"
	"errors"
)

// ErrorKind is decided by the adapter, so nothing else reads a host's error
// text.
type ErrorKind string

const (
	// NotFound is also Permanent.
	NotFound ErrorKind = "not_found"
	// RateLimited is also Transient.
	RateLimited ErrorKind = "rate_limited"
	// Transient includes an expired credential.
	Transient ErrorKind = "transient"
	Permanent ErrorKind = "permanent"
	Conflict  ErrorKind = "conflict"
)

type Error struct {
	Kind ErrorKind
	Err  error
}

func (e *Error) Error() string { return e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

func Classify(kind ErrorKind, err error) error {
	if err == nil {
		return nil
	}
	return &Error{Kind: kind, Err: err}
}

func KindOf(err error) ErrorKind {
	var failure *Error
	if errors.As(err, &failure) {
		return failure.Kind
	}
	return ""
}

func IsNotFound(err error) bool { return KindOf(err) == NotFound }

func IsRateLimited(err error) bool { return KindOf(err) == RateLimited }

// IsTransient is also true of a rate limit, and of a cancelled or expired
// context.
func IsTransient(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	kind := KindOf(err)
	return kind == Transient || kind == RateLimited
}

func IsPermanent(err error) bool {
	kind := KindOf(err)
	return kind == Permanent || kind == NotFound
}

func IsConflict(err error) bool { return KindOf(err) == Conflict }
