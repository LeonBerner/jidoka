package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
)

const (
	maxResponseBytes       = 32 << 20
	defaultRequestTimeout  = 15 * time.Second
	completeRequestTimeout = 90 * time.Second
)

// A Cancel in any answer goes to the stop function the link was made with.
type link interface {
	// next returns nil when no run came while it waited.
	next(ctx context.Context) (*runnerv1.RunRequest, error)
	heartbeat(ctx context.Context, runID string) error
	// sendEvents returns the sequence of the last event that the control plane
	// stored.
	sendEvents(ctx context.Context, runID string, events []json.RawMessage) (int64, error)
	complete(ctx context.Context, completion runnerv1.Completion) error
}

type client struct {
	base     string
	stream   *connect.Client[runnerv1.RunnerMessage, runnerv1.ControlMessage]
	exchange *connect.Client[runnerv1.ExchangeRequest, runnerv1.ExchangeResponse]
	refresh  *connect.Client[runnerv1.RefreshTokenRequest, runnerv1.RefreshedToken]
}

func newClient(base, token string) *client {
	base = strings.TrimRight(base, "/")
	// A stream needs HTTP/2: negotiated over TLS, and spoken from the start to
	// an http:// address. The other calls take whatever the network speaks.
	streaming := http.DefaultTransport.(*http.Transport).Clone()
	streaming.Protocols = new(http.Protocols)
	streaming.Protocols.SetHTTP2(true)
	streaming.Protocols.SetUnencryptedHTTP2(true)
	unary := &http.Client{Transport: bearer{token: token, next: http.DefaultTransport}}
	options := []connect.ClientOption{connect.WithCodec(runnerv1.Codec{}), connect.WithReadMaxBytes(maxResponseBytes)}
	return &client{
		base:     base,
		stream:   connect.NewClient[runnerv1.RunnerMessage, runnerv1.ControlMessage](&http.Client{Transport: bearer{token: token, next: streaming}}, base+"/api"+runnerv1.ConnectProcedure, options...),
		exchange: connect.NewClient[runnerv1.ExchangeRequest, runnerv1.ExchangeResponse](unary, base+"/api"+runnerv1.ExchangeProcedure, options...),
		refresh:  connect.NewClient[runnerv1.RefreshTokenRequest, runnerv1.RefreshedToken](unary, base+"/api"+runnerv1.RefreshTokenProcedure, options...),
	}
}

// transport falls back to long poll when a stream never worked but a plain
// exchange does, such as behind a proxy that speaks only HTTP/1.1.
type transport struct {
	stream    *stream
	poll      *longPoll
	log       io.Writer
	reconnect *reconnect

	mu       sync.Mutex
	fallback bool
}

func (t *transport) pick(ctx context.Context) (link, error) {
	t.mu.Lock()
	fallback := t.fallback
	t.mu.Unlock()
	if fallback {
		return t.poll, nil
	}
	_, err := t.stream.session(ctx)
	if err == nil || t.stream.worked.Load() || rejectedToken(err) || redirected(err) || ctx.Err() != nil {
		return t.stream, err
	}
	if _, polled := t.poll.exchange(ctx, 0); polled != nil {
		return nil, polled
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.fallback {
		t.fallback = true
		fmt.Fprintf(t.log, "tsune: the control plane at %s answers, but not over a stream (%v); asking it for runs by long poll instead\n", t.stream.client.base, err)
	}
	return t.poll, nil
}

func (t *transport) next(ctx context.Context) (*runnerv1.RunRequest, error) {
	answered, err := t.reconnect.wait(ctx, t.reach)
	if err != nil {
		return nil, err
	}
	var request *runnerv1.RunRequest
	l, err := t.pick(ctx)
	if err == nil {
		request, err = l.next(ctx)
	}
	if err != nil {
		t.reconnect.lost(answered)
	}
	return request, err
}

func (t *transport) reach(ctx context.Context) error {
	l, err := t.pick(ctx)
	if poll, ok := l.(*longPoll); ok {
		_, err = poll.exchange(ctx, 0)
	}
	return err
}

func (t *transport) heartbeat(ctx context.Context, runID string) error {
	l, err := t.pick(ctx)
	if err != nil {
		return err
	}
	return l.heartbeat(ctx, runID)
}

func (t *transport) sendEvents(ctx context.Context, runID string, events []json.RawMessage) (int64, error) {
	l, err := t.pick(ctx)
	if err != nil {
		return 0, err
	}
	return l.sendEvents(ctx, runID, events)
}

func (t *transport) complete(ctx context.Context, completion runnerv1.Completion) error {
	l, err := t.pick(ctx)
	if err != nil {
		return err
	}
	return l.complete(ctx, completion)
}

// reconnect lets one slot at a time try to reach the control plane, so the
// runner tries once per step for any number of slots.
type reconnect struct {
	first, limit time.Duration
	// Tests replace sleep.
	sleep func(context.Context, time.Duration)
	turn  chan struct{}

	mu sync.Mutex
	// answered is closed while the control plane answers. A failed ask swaps
	// in an open one, which the next answer closes.
	answered chan struct{}
	step     time.Duration
}

func newReconnect(first, limit time.Duration) *reconnect {
	return &reconnect{first: first, limit: limit, sleep: sleep, turn: make(chan struct{}, 1), answered: make(chan struct{})}
}

// wait returns the answer to pass to lost if the ask that follows fails.
func (r *reconnect) wait(ctx context.Context, try func(context.Context) error) (chan struct{}, error) {
	select {
	case r.turn <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-r.turn }()
	r.mu.Lock()
	answered, step := r.answered, r.step
	r.mu.Unlock()
	select {
	case <-answered:
		return answered, nil
	default:
	}
	r.sleep(ctx, jitteredBackoff(step))
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	err := try(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		r.step = min(max(2*step, r.first), r.limit)
		return nil, err
	}
	close(answered)
	return answered, nil
}

// An ask that followed an older answer changes nothing, because a slot
// reached the control plane after that answer.
func (r *reconnect) lost(answered chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.answered == answered {
		r.answered = make(chan struct{})
		r.step = r.first
	}
}

// RefreshToken asks the control plane for a new forge token for a run. The
// runner with this token executes the run, and a step about to start needs the
// token. It also
// asks for one for each repository that the run may read.
func RefreshToken(ctx context.Context, controlPlane, token, runID string) (runnerv1.RefreshedToken, error) {
	response, err := newClient(controlPlane, token).refresh.CallUnary(ctx, connect.NewRequest(&runnerv1.RefreshTokenRequest{RunID: runID}))
	if err != nil {
		return runnerv1.RefreshedToken{}, err
	}
	return *response.Msg, nil
}

type bearer struct {
	token string
	next  http.RoundTripper
}

// RoundTrip refuses a redirect itself, because http.Client gives back the 307 of a stream without a call of
// CheckRedirect.
func (b bearer) RoundTrip(request *http.Request) (*http.Response, error) {
	request = request.Clone(request.Context())
	request.Header.Set("Authorization", "Bearer "+b.token)
	response, err := b.next.RoundTrip(request)
	if err != nil || response.StatusCode/100 != 3 {
		return response, err
	}
	to, err := response.Location()
	if errors.Is(err, http.ErrNoLocation) {
		return response, nil
	}
	_ = response.Body.Close()
	const signIn = "a proxy in front of it possibly needs a sign-in"
	switch {
	case err != nil:
		return nil, &redirectError{"it redirects to an address that is not valid, and a runner follows no redirect"}
	case to.Scheme == request.URL.Scheme && to.Host == request.URL.Host:
		return nil, &redirectError{"it redirects to another page on the same host, and a runner follows no redirect. Possibly the address of the control plane has a wrong path, or " + signIn}
	}
	return nil, &redirectError{fmt.Sprintf("it redirects to %s://%s, and a runner follows no redirect. If your control plane is at that address, give the runner that address. If not, %s", to.Scheme, to.Host, signIn)}
}

type redirectError struct{ message string }

func (e *redirectError) Error() string { return e.message }

func redirected(err error) bool {
	_, ok := errors.AsType[*redirectError](err)
	return ok
}

type refusal struct{ ack runnerv1.Ack }

func (r *refusal) Error() string {
	return fmt.Sprintf("the control plane refused the %s of run %s: %s", r.ack.Of, r.ack.RunID, r.ack.Error)
}

func acknowledged(ack runnerv1.Ack) (runnerv1.Ack, error) {
	if ack.Error != "" {
		return ack, &refusal{ack}
	}
	return ack, nil
}

func refusedForGood(err error) bool {
	var refused *refusal
	return errors.As(err, &refused) && !refused.ack.Retry
}

func notActive(err error) bool {
	refused, ok := errors.AsType[*refusal](err)
	return ok && refused.ack.Error == runnerv1.RunNotActive
}

func retryable(err error) bool {
	var ended *streamEnded
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ended) {
		return true
	}
	var refused *refusal
	if errors.As(err, &refused) {
		return refused.ack.Retry
	}
	var failure *connect.Error
	if !errors.As(err, &failure) {
		return false
	}
	switch failure.Code() {
	// connect also gives CodeCanceled to a broken connection. The runner itself cancels no call of retry.
	case connect.CodeCanceled, connect.CodeUnavailable, connect.CodeDeadlineExceeded, connect.CodeResourceExhausted, connect.CodeAborted, connect.CodeInternal, connect.CodeUnknown:
		return true
	}
	return false
}

func rejectedToken(err error) bool {
	return connect.CodeOf(err) == connect.CodeUnauthenticated
}
