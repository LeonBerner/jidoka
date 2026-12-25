package engine

import "fmt"

// RefusedError says why Jidoka does not do what a person asked of a job.
type RefusedError struct {
	Because Because
	err     error
}

type Because int

const (
	StateForbids Because = iota
	AskInvalid
	ForgeSilent
)

func (e *RefusedError) Error() string { return e.err.Error() }

func (e *RefusedError) Unwrap() error { return e.err }

func refused(because Because, format string, args ...any) error {
	return &RefusedError{Because: because, err: fmt.Errorf(format, args...)}
}
