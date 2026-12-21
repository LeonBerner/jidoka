package controlplane

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

const (
	maxRunnerMessageBytes = maxRequestBytes + 3*runnerv1.MaxPatchBytes
	defaultRunnerBackstop = 5 * time.Second
)

var errNotYours = errors.New("belongs to another runner")

func (s *Server) mountRunnerProtocol(mux *http.ServeMux) {
	options := []connect.HandlerOption{connect.WithCodec(runnerv1.Codec{}), connect.WithReadMaxBytes(maxRunnerMessageBytes), s.hideInternalErrors(), callCodes()}
	mount := func(procedure string, handler http.Handler) {
		mux.Handle("/api"+procedure, http.StripPrefix("/api", s.requireRunner(handler)))
	}
	timedCall := func(procedure string, handler http.Handler) {
		mux.Handle("/api"+procedure, http.StripPrefix("/api", s.timed(strings.TrimPrefix(procedure, "/"), s.requireRunner(handler))))
	}
	mount(runnerv1.ConnectProcedure, s.outliveTimeouts(s.counted(streamRunner, connect.NewBidiStreamHandler(runnerv1.ConnectProcedure, s.connectRunner, options...))))
	timedCall(runnerv1.ExchangeProcedure, connect.NewUnaryHandler(runnerv1.ExchangeProcedure, s.exchange, options...))
	timedCall(runnerv1.RefreshTokenProcedure, connect.NewUnaryHandler(runnerv1.RefreshTokenProcedure, s.refreshToken, options...))
}

type runnerKey struct{}

type runnerCaller struct{ name, token string }

func runnerFrom(ctx context.Context) runnerCaller {
	caller, _ := ctx.Value(runnerKey{}).(runnerCaller)
	return caller
}

// Session cookies are ignored, so a person's session can never act as a runner.
func (s *Server) requireRunner(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		name, status, err := s.authenticateRunner(r.Context(), token)
		if status >= http.StatusInternalServerError {
			err = s.internal(r.URL.Path, err)
		}
		if err != nil {
			refusedWith(r.Context(), status)
			writeConnectError(w, status, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), runnerKey{}, runnerCaller{name: name, token: token})))
	})
}

func (s *Server) authenticateRunner(ctx context.Context, token string) (string, int, error) {
	if token == "" {
		return "", http.StatusUnauthorized, errors.New("a bearer token is required")
	}
	auth, err := s.identity.Authenticate(ctx, token)
	if errors.Is(err, identity.ErrNotFound) {
		return "", http.StatusUnauthorized, errors.New("invalid token")
	}
	if err != nil {
		return "", http.StatusInternalServerError, err
	}
	if auth.Role == identity.RoleAll && publicAuthActive(s.state().config) {
		return "", http.StatusForbidden, errors.New("legacy unscoped role-less tokens are disabled on public deployments; create a typed runner token")
	}
	if !identity.Allows(auth.Role, identity.RoleRunner) {
		return "", http.StatusForbidden, fmt.Errorf("token %q is a %s token and cannot do this; it needs a %s token", auth.Name, auth.Role, identity.RoleRunner)
	}
	return auth.Name, 0, nil
}

type runnerSession struct {
	server *Server
	name   string
	hello  runnerv1.Hello

	mu   sync.Mutex
	held map[string]string
}

func (s *Server) openRunnerSession(ctx context.Context, name string, hello runnerv1.Hello) (*runnerSession, error) {
	labels, err := config.NormalizeLabels(hello.Labels)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("labels: %w", err))
	}
	hello.Labels = labels
	if err := s.fleet.RecordRunner(ctx, name, hello); errors.Is(err, fleet.ErrBeyondFirstHello) {
		return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf("runner %q: %w. A runner may claim no more than its first hello did. To change what it claims, an admin removes it on the Runners page, or regenerates its token, and it registers again", name, err))
	} else if err != nil {
		return nil, apiError(err)
	}
	return &runnerSession{server: s, name: name, hello: hello, held: map[string]string{}}, nil
}

func (r *runnerSession) assign(ctx context.Context) (*runnerv1.RunRequest, error) {
	var assigned *runnerv1.RunRequest
	_, err := r.assignMany(ctx, 1, func(run *runnerv1.RunRequest) { assigned = run })
	return assigned, err
}

// assignMany claims up to most runs at once, holds each and gives it to give
// as soon as it is ready, one at a time, even when it also returns an error.
func (r *runnerSession) assignMany(ctx context.Context, most int, give func(*runnerv1.RunRequest)) (int, error) {
	return r.server.engine.AssignMany(ctx, r.name, r.hello, most, func(run *runnerv1.RunRequest) {
		r.hold(run.RunID, run.JobID)
		give(run)
	})
}

func (r *runnerSession) hold(runID, jobID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.held[runID] = jobID
}

func (r *runnerSession) release(runID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.held, runID)
}

func (r *runnerSession) stopped(ctx context.Context, jobIDs map[string]bool) []string {
	r.mu.Lock()
	var changed []string
	for runID, jobID := range r.held {
		if jobIDs[jobID] {
			changed = append(changed, runID)
		}
	}
	r.mu.Unlock()
	var stop []string
	for _, runID := range changed {
		if r.shouldStop(ctx, runID) {
			r.release(runID)
			stop = append(stop, runID)
		}
	}
	return stop
}

func (r *runnerSession) shouldStop(ctx context.Context, runID string) bool {
	run, err := r.server.ownedRun(ctx, r.name, runID)
	if err != nil {
		return !mayRetry(err)
	}
	if run.Status != runs.Running {
		return true
	}
	job, err := r.server.store.Job(ctx, run.JobID)
	if err != nil {
		return !mayRetry(err)
	}
	return runs.Run{State: run.Status, CancelRequested: run.CancelRequested}.ShouldStop(job.State == jobs.Working)
}

func (r *runnerSession) answer(ctx context.Context, message runnerv1.RunnerMessage) *runnerv1.ControlMessage {
	switch {
	case message.Heartbeat != nil:
		return r.heartbeat(ctx, message.Heartbeat.RunID)
	case message.Events != nil:
		return &runnerv1.ControlMessage{Ack: r.ingest(ctx, *message.Events)}
	case message.Completion != nil:
		return &runnerv1.ControlMessage{Ack: r.complete(ctx, *message.Completion)}
	}
	return nil
}

func (r *runnerSession) heartbeat(ctx context.Context, runID string) *runnerv1.ControlMessage {
	run, err := r.server.ownedRun(ctx, r.name, runID)
	if err == nil {
		err = r.server.fleet.TouchRunner(ctx, r.name)
	}
	stop := false
	if err == nil {
		stop, err = r.server.engine.Heartbeat(ctx, runID)
	}
	if err != nil && mayRetry(err) {
		fmt.Fprintf(r.server.log, "jidoka: heartbeat of run %s from runner %s failed: %v\n", runID, r.name, err)
		return nil
	}
	if err != nil || stop {
		r.release(runID)
		return &runnerv1.ControlMessage{Cancel: &runnerv1.Cancel{RunID: runID}}
	}
	r.hold(runID, run.JobID)
	return nil
}

func (r *runnerSession) ingest(ctx context.Context, events runnerv1.Events) *runnerv1.Ack {
	ack := &runnerv1.Ack{RunID: events.RunID, Of: runnerv1.AckEvents}
	start := time.Now()
	defer func() {
		outcome := ingestStored
		if ack.Error != "" {
			outcome = ingestRefused
		}
		r.server.served.ingest.Observe(time.Since(start).Seconds(), outcome)
	}()
	size := 0
	for _, event := range events.Events {
		size += len(event)
	}
	if size > runnerv1.MaxRunEventBatchBytes {
		return refused(ack, fmt.Errorf("%w: the batch is larger than %d bytes", runstore.ErrInvalidEvents, runnerv1.MaxRunEventBatchBytes))
	}
	if _, err := r.server.ownedRun(ctx, r.name, events.RunID); err != nil {
		return refused(ack, err)
	}
	cursor, err := r.server.runs.IngestEvents(ctx, events.RunID, events.Events)
	if err != nil {
		return refused(ack, err)
	}
	ack.Cursor = cursor
	return ack
}

func (r *runnerSession) complete(ctx context.Context, completion runnerv1.Completion) *runnerv1.Ack {
	ack := &runnerv1.Ack{RunID: completion.RunID, Of: runnerv1.AckCompletion}
	run, err := r.server.ownedRun(ctx, r.name, completion.RunID)
	if err != nil {
		return refused(ack, err)
	}
	// The run is let go first, so the change its completion commits does not
	// stop it.
	r.release(run.ID)
	if err := r.server.engine.Complete(ctx, run.ID, completion); err != nil {
		if mayRetry(err) {
			fmt.Fprintf(r.server.log, "jidoka: run %s finished, but recording it failed and the runner will retry: %v\n", run.ID, err)
			r.hold(run.ID, run.JobID)
		}
		return refused(ack, err)
	}
	return ack
}

func refused(ack *runnerv1.Ack, err error) *runnerv1.Ack {
	ack.Error = err.Error()
	ack.Retry = mayRetry(err)
	return ack
}

func mayRetry(err error) bool {
	for _, final := range []error{runstore.ErrNotActive, runstore.ErrNotFound, jobstore.ErrNotFound, runstore.ErrInvalidEvents, engine.ErrInvalidCompletion, errNotYours} {
		if errors.Is(err, final) {
			return false
		}
	}
	return true
}

func (s *Server) ownedRun(ctx context.Context, runner, runID string) (runstore.Run, error) {
	run, err := s.runs.Get(ctx, runID)
	if err != nil {
		return runstore.Run{}, err
	}
	if run.Runner != runner {
		return runstore.Run{}, fmt.Errorf("run %s %w", run.ID, errNotYours)
	}
	return run, nil
}

func checkMessage(message runnerv1.RunnerMessage) error {
	set := 0
	for _, field := range []bool{message.Hello != nil, message.Ready != nil, message.Heartbeat != nil, message.Events != nil, message.Completion != nil} {
		if field {
			set++
		}
	}
	if set != 1 {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("a runner message sets exactly one field, and this one sets %d", set))
	}
	return nil
}

func (s *Server) exchange(ctx context.Context, request *connect.Request[runnerv1.ExchangeRequest]) (*connect.Response[runnerv1.ExchangeResponse], error) {
	session, err := s.openRunnerSession(ctx, runnerFrom(ctx).name, request.Msg.Hello)
	if err != nil {
		return nil, err
	}
	// Watch before the first look for a run, so that a run queued meanwhile
	// wakes the wait.
	w, unwatch := s.feed.watch("")
	defer unwatch()
	answers := []runnerv1.ControlMessage{}
	readies := 0
	for _, message := range request.Msg.Messages {
		if err := checkMessage(message); err != nil {
			return nil, err
		}
		switch {
		case message.Hello != nil:
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("an exchange carries its hello in hello, not in messages"))
		case message.Ready != nil:
			readies++
		default:
			if answer := session.answer(ctx, message); answer != nil {
				answers = append(answers, *answer)
			}
		}
	}
	reply := func() (*connect.Response[runnerv1.ExchangeResponse], error) {
		return connect.NewResponse(&runnerv1.ExchangeResponse{Messages: answers}), nil
	}
	wait := time.NewTimer(min(time.Duration(max(request.Msg.WaitMillis, 0))*time.Millisecond, runnerv1.MaxExchangeWait))
	defer wait.Stop()
	backstop := time.NewTicker(s.runnerBackstop)
	defer backstop.Stop()
	for look := true; ; {
		for look && readies > 0 {
			run, err := session.assign(ctx)
			if err != nil {
				return nil, apiError(err)
			}
			if run == nil {
				break
			}
			answers = append(answers, runnerv1.ControlMessage{Run: run})
			readies--
		}
		if readies == 0 || len(answers) > 0 || request.Msg.WaitMillis <= 0 {
			return reply()
		}
		look = true
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-s.feed.closed:
			return reply()
		case <-wait.C:
			return reply()
		case <-w.wake:
			look = len(changedJobs(w.take())) > 0
		case <-backstop.C:
		}
	}
}

func changedJobs(changes []change) map[string]bool {
	jobs := map[string]bool{}
	for _, c := range changes {
		if !c.output {
			jobs[c.job] = true
		}
	}
	return jobs
}

func (s *Server) refreshToken(ctx context.Context, request *connect.Request[runnerv1.RefreshTokenRequest]) (*connect.Response[runnerv1.RefreshedToken], error) {
	runID := request.Msg.RunID
	if _, err := s.ownedRun(ctx, runnerFrom(ctx).name, runID); errors.Is(err, errNotYours) {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	} else if err != nil {
		return nil, lookupError("run", runID, err)
	}
	token, err := s.engine.RunToken(ctx, runID)
	if errors.Is(err, engine.ErrNoGitHubApp) {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&token), nil
}
