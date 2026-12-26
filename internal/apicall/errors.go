package apicall

import (
	"errors"
	"fmt"

	"connectrpc.com/connect"

	"github.com/LeonBerner/tsune/internal/engine"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/fleet"
	"github.com/LeonBerner/tsune/internal/identity"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/access"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/sources"
)

var refusedCodes = map[engine.Because]connect.Code{
	engine.StateForbids: connect.CodeFailedPrecondition,
	engine.AskInvalid:   connect.CodeInvalidArgument,
	engine.ForgeSilent:  connect.CodeUnavailable,
}

func Error(err error) error {
	var coded *connect.Error
	var refused *engine.RefusedError
	switch {
	case errors.As(err, &coded):
		return err
	case errors.As(err, &refused):
		return connect.NewError(refusedCodes[refused.Because], err)
	case access.Permanent(err):
		return connect.NewError(connect.CodePermissionDenied, err)
	case access.Refused(err) != nil, errors.As(err, new(*engine.BranchUnreadError)), errors.Is(err, engine.ErrReadUnanswered):
		return connect.NewError(connect.CodeUnavailable, err)
	case errors.Is(err, record.ErrNotFound), errors.Is(err, identity.ErrNotFound), errors.Is(err, fleet.ErrNotFound), errors.Is(err, factory.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, identity.ErrLastAdmin):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, sources.ErrInvalidRequest), errors.Is(err, jobs.ErrNoCheckpoint), errors.Is(err, jobs.ErrNoHeldPush), errors.Is(err, record.ErrInvalidResumeStep), errors.Is(err, record.ErrInvalidBudget):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, record.ErrNotActive), errors.Is(err, fleet.ErrRunnerBusy), errors.Is(err, fleet.ErrRunnerOnline),
		errors.Is(err, jobs.ErrEnded), errors.Is(err, jobs.ErrStillWorking), errors.Is(err, jobs.ErrWaitsForChecks), errors.Is(err, jobs.ErrIssueTaken), errors.Is(err, jobs.ErrNotWaiting), errors.Is(err, jobs.ErrNotItsPR), errors.Is(err, engine.ErrGateUnresumable), errors.Is(err, sources.ErrCannotFork):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return connect.NewError(connect.CodeInternal, err)
}

func LookupError(kind, id string, err error) error {
	if errors.Is(err, record.ErrNotFound) {
		return connect.NewError(connect.CodeNotFound, fmt.Errorf("%s %q not found", kind, id))
	}
	return Error(err)
}

func Invalid(format string, args ...any) error {
	return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(format, args...))
}
