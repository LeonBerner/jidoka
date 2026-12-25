package apicall

import (
	"errors"
	"fmt"

	"connectrpc.com/connect"

	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/sources"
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
	case errors.Is(err, jobstore.ErrNotFound), errors.Is(err, runstore.ErrNotFound), errors.Is(err, identity.ErrNotFound), errors.Is(err, fleet.ErrNotFound), errors.Is(err, factory.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, identity.ErrLastAdmin):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, sources.ErrInvalidRequest), errors.Is(err, jobs.ErrNoCheckpoint), errors.Is(err, jobs.ErrNoHeldPush), errors.Is(err, jobstore.ErrInvalidResumeStep), errors.Is(err, jobstore.ErrInvalidBudget):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, runstore.ErrNotActive), errors.Is(err, fleet.ErrRunnerBusy), errors.Is(err, fleet.ErrRunnerOnline),
		errors.Is(err, jobs.ErrEnded), errors.Is(err, jobs.ErrStillWorking), errors.Is(err, jobs.ErrIssueTaken), errors.Is(err, jobs.ErrNotWaiting), errors.Is(err, jobs.ErrNotItsPR), errors.Is(err, engine.ErrGateUnresumable), errors.Is(err, sources.ErrCannotFork):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return connect.NewError(connect.CodeInternal, err)
}

func LookupError(kind, id string, err error) error {
	if errors.Is(err, jobstore.ErrNotFound) || errors.Is(err, runstore.ErrNotFound) {
		return connect.NewError(connect.CodeNotFound, fmt.Errorf("%s %q not found", kind, id))
	}
	return Error(err)
}

func Invalid(format string, args ...any) error {
	return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(format, args...))
}
