package conformance

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// patience is how long a case waits for something a runner must do.
const patience = 30 * time.Second

// exchangeStream is the stream number of a message that came in an Exchange.
const exchangeStream = 0

// plane is the control plane of one case. It serves the runner protocol over
// a stream, or only by Exchange, records every call and message, answers as
// the case scripts it, and notes each message that breaks the spec.
type plane struct {
	t       *testing.T
	token   string
	streams bool
	server  *httptest.Server

	mu    sync.Mutex
	queue []runnerv1.RunRequest
	// calls holds when each call of the runner protocol came.
	calls   []time.Time
	got     []received
	sent    []answered
	hellos  []runnerv1.Hello
	live    map[int]*stream
	opened  int
	dropped int
	waiting int
	given   map[string]bool
	// warm holds the runs given with warm.
	warm     map[string]bool
	held     map[string]bool
	invalid  map[string]bool
	runs     map[string]*runState
	problems []string

	// rejecting answers every call unauthenticated.
	rejecting bool
	// welcomeDelay holds a stream's welcome back for a while.
	welcomeDelay time.Duration
	// onEvents, onCompletion and onHeartbeat script the answers. Each is
	// called with the plane locked and must not call it. onCompletion's
	// drop ends the stream instead of answering.
	onEvents     func(events runnerv1.Events, ack *runnerv1.Ack)
	onCompletion func(completion runnerv1.Completion, ack *runnerv1.Ack) (drop bool)
	onHeartbeat  func(runID string) (cancel bool)
}

// received is one message from the runner, on a stream or in an Exchange.
type received struct {
	at     time.Time
	stream int
	runnerv1.RunnerMessage
}

type answered struct {
	at     time.Time
	stream int
	runnerv1.ControlMessage
}

// runState is what the plane knows of a run it gave out.
type runState struct {
	// stored is the sequence of the last event the plane stored, or claimed
	// to have stored.
	stored int64
	// unanswered says an events message waits for its ack.
	unanswered bool
	completed  bool
	// refused holds the sequences of events refused for good.
	refused map[int64]bool
}

func newPlane(t *testing.T, streams bool) *plane {
	random := make([]byte, 16)
	_, _ = rand.Read(random)
	p := &plane{
		t: t, token: "conformance-" + hex.EncodeToString(random), streams: streams,
		live: map[int]*stream{}, given: map[string]bool{}, warm: map[string]bool{}, held: map[string]bool{}, invalid: map[string]bool{}, runs: map[string]*runState{},
	}
	mux := http.NewServeMux()
	codec := connect.WithCodec(runnerv1.Codec{})
	mux.Handle("/api"+runnerv1.ConnectProcedure, http.StripPrefix("/api", connect.NewBidiStreamHandler(runnerv1.ConnectProcedure, p.connect, codec)))
	mux.Handle("/api"+runnerv1.ExchangeProcedure, http.StripPrefix("/api", connect.NewUnaryHandler(runnerv1.ExchangeProcedure, p.exchange, codec)))
	p.server = httptest.NewUnstartedServer(p.authenticate(mux))
	if streams {
		p.server.Config.Protocols = new(http.Protocols)
		p.server.Config.Protocols.SetHTTP1(true)
		p.server.Config.Protocols.SetUnencryptedHTTP2(true)
	}
	p.server.Start()
	t.Cleanup(p.server.Close)
	t.Cleanup(p.report)
	return p
}

func (p *plane) target() Target {
	return Target{ControlPlane: p.server.URL, Token: p.token}
}

// problem notes a break of the spec, reported when the case ends. The plane
// must be locked.
func (p *plane) problem(format string, args ...any) {
	if problem := fmt.Sprintf(format, args...); !slices.Contains(p.problems, problem) {
		p.problems = append(p.problems, problem)
	}
}

func (p *plane) report() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, problem := range p.problems {
		p.t.Error(problem)
	}
}

// authenticate checks the bearer token of every call of the runner protocol:
// "Every call sends Authorization: Bearer <runner token>."
func (p *plane) authenticate(next http.Handler) http.Handler {
	refusals := connect.NewErrorWriter()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api"+runnerv1.ServicePath) {
			http.NotFound(w, r)
			return
		}
		p.mu.Lock()
		p.calls = append(p.calls, time.Now())
		rejecting := p.rejecting
		if !rejecting && r.Header.Get("Authorization") != "Bearer "+p.token {
			p.problem("a call to %s came without Authorization: Bearer <runner token>", r.URL.Path)
			rejecting = true
		}
		p.mu.Unlock()
		if rejecting {
			_ = refusals.Write(w, r, connect.NewError(connect.CodeUnauthenticated, errors.New("this control plane does not know the token")))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (p *plane) give(runs ...runnerv1.RunRequest) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.queue = append(p.queue, runs...)
}

// take waits for a queued run while ctx lasts, and gives it out for a ready
// on stream.
func (p *plane) take(ctx context.Context, stream int) *runnerv1.RunRequest {
	for {
		p.mu.Lock()
		if len(p.queue) > 0 && ctx.Err() == nil {
			run := p.queue[0]
			p.queue = p.queue[1:]
			p.given[run.RunID] = true
			p.warm[run.RunID] = run.Warm != nil
			if runnerv1.ValidRunID(run.RunID) {
				p.held[run.RunID] = true
			} else {
				p.invalid[run.RunID] = true
			}
			// The ready stops waiting as its run is held, under one lock, so
			// a ready that comes in between counts each slot once.
			if live, ok := p.live[stream]; ok {
				live.readies--
			} else if stream == exchangeStream {
				p.waiting--
			}
			p.mu.Unlock()
			return &run
		}
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// putBack queues a run again that never reached the runner.
func (p *plane) putBack(run runnerv1.RunRequest) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.given, run.RunID)
	delete(p.held, run.RunID)
	p.queue = append([]runnerv1.RunRequest{run}, p.queue...)
}

// sayHello records a hello and checks it: "harnesses: steps, and every agent
// harness the runner found" and "slots: How many runs the runner executes at
// once". The plane must be locked.
func (p *plane) sayHello(hello runnerv1.Hello) {
	p.hellos = append(p.hellos, hello)
	if !slices.Contains(hello.Harnesses, runnerv1.StepsHarness) {
		p.problem("a hello's harnesses %q do not include %q", hello.Harnesses, runnerv1.StepsHarness)
	}
	if hello.Slots < 1 {
		p.problem("a hello says the runner has %d slots", hello.Slots)
	}
}

func (p *plane) slots() int {
	if len(p.hellos) == 0 {
		return 1
	}
	return p.hellos[len(p.hellos)-1].Slots
}

// receive records a message from the runner and checks it against the spec.
func (p *plane) receive(stream int, message runnerv1.RunnerMessage) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.got = append(p.got, received{at: time.Now(), stream: stream, RunnerMessage: message})
	set := 0
	for _, field := range []bool{message.Hello != nil, message.Ready != nil, message.Heartbeat != nil, message.Events != nil, message.Completion != nil} {
		if field {
			set++
		}
	}
	if set != 1 {
		p.problem("a runner message sets %d fields: \"A RunnerMessage sets exactly one field.\"", set)
		return
	}
	switch {
	case message.Hello != nil:
		p.problem("a hello came after the first message of a stream, or in an Exchange's messages: hello \"is valid only as the first message\"")
	case message.Ready != nil:
		p.ready(stream)
	case message.Heartbeat != nil:
		p.actOn(message.Heartbeat.RunID)
	case message.Events != nil:
		p.actOn(message.Events.RunID)
		p.checkEvents(*message.Events)
	case message.Completion != nil:
		p.actOn(message.Completion.RunID)
		p.checkCompletion(*message.Completion)
	}
}

// ready checks that a ready asks for a free slot: "The runner sends one ready
// for each free slot."
func (p *plane) ready(stream int) {
	open := p.waiting
	if live, ok := p.live[stream]; ok {
		if !live.welcomed {
			p.problem("a ready came on stream %d before its welcome", stream)
		}
		live.readies++
		open = live.readies
	} else if stream != exchangeStream {
		return
	}
	if open+len(p.held) > p.slots() {
		p.problem("a ready came with no free slot: %d slots, %d runs held and %d readies already waiting", p.slots(), len(p.held), open-1)
	}
}

// actOn checks a message names a run the runner was given: "A runner can act
// only on runs that the control plane assigned to that name."
func (p *plane) actOn(runID string) {
	switch {
	case p.invalid[runID]:
		p.problem("the runner acted on run %q, whose ID is not run_ and 24 hex characters, so it must never take it", runID)
	case !p.given[runID]:
		p.problem("the runner sent a message for run %q, which it was never given", runID)
	}
}

func (p *plane) run(runID string) *runState {
	state, ok := p.runs[runID]
	if !ok {
		state = &runState{refused: map[int64]bool{}}
		p.runs[runID] = state
	}
	return state
}

// checkEvents checks one events message: "events holds at most 128 RunEvent
// objects and 512 KiB in all", "Sequences increase by one from 1 within a
// run", "Only one events message per run is unanswered at a time" and "the
// runner sends its last events, then completion".
func (p *plane) checkEvents(message runnerv1.Events) {
	state := p.run(message.RunID)
	if len(message.Events) == 0 {
		return
	}
	if len(message.Events) > runnerv1.MaxRunEventBatch {
		p.problem("an events message for run %s holds %d events, more than %d", message.RunID, len(message.Events), runnerv1.MaxRunEventBatch)
	}
	size := 0
	for _, raw := range message.Events {
		size += len(raw)
	}
	if size > runnerv1.MaxRunEventBatchBytes {
		p.problem("an events message for run %s holds %d bytes of events, more than %d", message.RunID, size, runnerv1.MaxRunEventBatchBytes)
	}
	events, err := decode(message.Events)
	if err != nil {
		p.problem("an events message for run %s: %v", message.RunID, err)
		return
	}
	if state.completed {
		p.problem("events for run %s came after its completion", message.RunID)
	}
	if state.unanswered {
		p.problem("an events message for run %s came while another one for it was unanswered", message.RunID)
	}
	state.unanswered = true
	if first := events[0].Sequence; len(state.refused) == 0 && first > state.stored+1 {
		p.problem("the events of run %s jump from sequence %d to %d", message.RunID, state.stored, first)
	}
}

// decode reads a batch of events and checks each and their order.
func decode(batch []json.RawMessage) ([]runnerv1.RunEvent, error) {
	events := make([]runnerv1.RunEvent, len(batch))
	for i, raw := range batch {
		if err := json.Unmarshal(raw, &events[i]); err != nil {
			return nil, fmt.Errorf("event %d is not a RunEvent: %w", i, err)
		}
		event := events[i]
		if event.Type == "" {
			return nil, fmt.Errorf("event %d has no type", event.Sequence)
		}
		if _, err := time.Parse(time.RFC3339Nano, event.Time); err != nil {
			return nil, fmt.Errorf("event %d has time %q, which is not RFC 3339", event.Sequence, event.Time)
		}
		if i > 0 && event.Sequence != events[i-1].Sequence+1 {
			return nil, fmt.Errorf("event %d follows event %d: \"Sequences increase by one\"", event.Sequence, events[i-1].Sequence)
		}
	}
	return events, nil
}

// states are the ends a completion may report.
var states = []string{"succeeded", "failed", "cancelled", "timed_out", "waiting"}

// warmOutcomes are how a run with warm may start.
var warmOutcomes = []runnerv1.WarmOutcome{runnerv1.WarmHit, runnerv1.WarmBuilt, runnerv1.WarmCold}

func (p *plane) checkCompletion(completion runnerv1.Completion) {
	if !slices.Contains(states, completion.State) {
		p.problem("run %s completed in state %q, which is not one of %q", completion.RunID, completion.State, states)
	}
	if had := p.warm[completion.RunID]; (had && !slices.Contains(warmOutcomes, completion.Warm)) || (!had && completion.Warm != "") {
		p.problem("run %s completed with warm %q, given with warm %v: \"It is `hit`, `built` or `cold` for a run whose request had `warm`, and empty for one without.\"", completion.RunID, completion.Warm, had)
	}
	p.run(completion.RunID).completed = true
}

// answerEvents acks an events message as the case scripts it, and stores
// what the ack says was stored.
func (p *plane) answerEvents(message runnerv1.Events) runnerv1.Ack {
	p.mu.Lock()
	defer p.mu.Unlock()
	state := p.run(message.RunID)
	ack := runnerv1.Ack{RunID: message.RunID, Of: runnerv1.AckEvents, Cursor: state.stored}
	events, _ := decode(message.Events)
	if len(events) > 0 {
		ack.Cursor = max(ack.Cursor, events[len(events)-1].Sequence)
	}
	if p.onEvents != nil {
		p.onEvents(message, &ack)
	}
	switch {
	case ack.Error == "":
		state.stored = max(state.stored, ack.Cursor)
	case !ack.Retry:
		for _, event := range events {
			state.refused[event.Sequence] = true
		}
	}
	state.unanswered = false
	return ack
}

// answerCompletion acks a completion as the case scripts it, or says to end
// the stream instead.
func (p *plane) answerCompletion(completion runnerv1.Completion) (runnerv1.Ack, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ack := runnerv1.Ack{RunID: completion.RunID, Of: runnerv1.AckCompletion}
	drop := false
	if p.onCompletion != nil {
		drop = p.onCompletion(completion, &ack)
	}
	if !drop && (ack.Error == "" || !ack.Retry) {
		delete(p.held, completion.RunID)
	}
	return ack, drop
}

func (p *plane) answerHeartbeat(runID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.onHeartbeat != nil && p.onHeartbeat(runID)
}

// stream is one stream the plane holds open.
type stream struct {
	number int
	bidi   *connect.BidiStream[runnerv1.RunnerMessage, runnerv1.ControlMessage]
	ctx    context.Context
	drop   context.CancelFunc
	// welcomed and readies are guarded by the plane's lock.
	welcomed bool
	readies  int

	sending sync.Mutex
}

func (p *plane) send(s *stream, message runnerv1.ControlMessage) error {
	s.sending.Lock()
	defer s.sending.Unlock()
	// Stamped before Send: the runner may answer, and its answer be
	// recorded, before Send returns.
	at := time.Now()
	if err := s.bidi.Send(&message); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sent = append(p.sent, answered{at: at, stream: s.number, ControlMessage: message})
	return nil
}

// connect serves one stream: "The runner opens Connect and sends hello",
// then a welcome, a run for each ready and the answers to the rest.
func (p *plane) connect(ctx context.Context, bidi *connect.BidiStream[runnerv1.RunnerMessage, runnerv1.ControlMessage]) error {
	first, err := bidi.Receive()
	if err != nil {
		return err
	}
	ctx, drop := context.WithCancel(ctx)
	defer drop()
	p.mu.Lock()
	p.opened++
	s := &stream{number: p.opened, bidi: bidi, ctx: ctx, drop: drop}
	p.got = append(p.got, received{at: time.Now(), stream: s.number, RunnerMessage: *first})
	if first.Hello == nil {
		p.problem("stream %d opened with something other than hello: hello \"is the first message on a stream\"", s.number)
		p.mu.Unlock()
		return connect.NewError(connect.CodeInvalidArgument, errors.New("a stream opens with hello"))
	}
	p.sayHello(*first.Hello)
	p.live[s.number] = s
	p.mu.Unlock()
	var answering sync.WaitGroup
	defer func() {
		drop()
		answering.Wait()
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(p.live, s.number)
	}()

	// Each message is checked as it arrives, so one sent before the welcome
	// is seen as such.
	incoming := make(chan runnerv1.RunnerMessage)
	go func() {
		defer drop()
		for {
			message, err := bidi.Receive()
			if err != nil {
				return
			}
			p.receive(s.number, *message)
			select {
			case incoming <- *message:
			case <-ctx.Done():
				return
			}
		}
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(p.welcomeDelay):
	}
	p.mu.Lock()
	s.welcomed = true
	p.mu.Unlock()
	if err := p.send(s, runnerv1.ControlMessage{Welcome: &runnerv1.Welcome{}}); err != nil {
		return err
	}

	for {
		select {
		case <-ctx.Done():
			return connect.NewError(connect.CodeUnavailable, errors.New("the conformance control plane ended the stream"))
		case message := <-incoming:
			switch {
			case message.Ready != nil:
				answering.Go(func() {
					if run := p.take(ctx, s.number); run != nil {
						if p.send(s, runnerv1.ControlMessage{Run: run}) != nil {
							p.putBack(*run)
						}
					}
				})
			case message.Heartbeat != nil:
				if p.answerHeartbeat(message.Heartbeat.RunID) {
					_ = p.send(s, runnerv1.ControlMessage{Cancel: &runnerv1.Cancel{RunID: message.Heartbeat.RunID}})
				}
			case message.Events != nil:
				ack := p.answerEvents(*message.Events)
				_ = p.send(s, runnerv1.ControlMessage{Ack: &ack})
			case message.Completion != nil:
				ack, dropStream := p.answerCompletion(*message.Completion)
				if dropStream {
					p.mu.Lock()
					p.dropped++
					p.mu.Unlock()
					drop()
					continue
				}
				_ = p.send(s, runnerv1.ControlMessage{Ack: &ack})
			}
		}
	}
}

// exchange serves the fallback: "The runner sends one waiting Exchange with
// one ready for each free slot. It sends heartbeat, events and completion in
// their own Exchange with no wait."
func (p *plane) exchange(ctx context.Context, request *connect.Request[runnerv1.ExchangeRequest]) (*connect.Response[runnerv1.ExchangeResponse], error) {
	call := request.Msg
	readies := 0
	for _, message := range call.Messages {
		if message.Ready != nil {
			readies++
		}
	}
	p.mu.Lock()
	p.sayHello(call.Hello)
	if p.streams && p.dropped == 0 {
		p.problem("the runner called Exchange although no stream had failed: \"A runner uses Exchange when Connect fails and Exchange succeeds.\"")
	}
	switch {
	case readies > 0 && (len(call.Messages) != 1 || call.WaitMillis <= 0):
		p.problem("an Exchange with a ready holds %d messages and waits %d ms; it must hold the one ready and wait", len(call.Messages), call.WaitMillis)
	case readies == 0 && call.WaitMillis != 0:
		p.problem("an Exchange without a ready waits %d ms; heartbeat, events and completion go \"in their own Exchange with no wait\"", call.WaitMillis)
	}
	p.waiting += readies
	p.mu.Unlock()
	// unanswered counts the readies take gave no run, which still wait.
	unanswered := readies
	defer func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.waiting -= unanswered
	}()

	var answers []runnerv1.ControlMessage
	for _, message := range call.Messages {
		p.receive(exchangeStream, message)
		switch {
		case message.Ready != nil:
			wait, cancel := context.WithTimeout(ctx, min(time.Duration(call.WaitMillis)*time.Millisecond, runnerv1.MaxExchangeWait))
			run := p.take(wait, exchangeStream)
			cancel()
			if run != nil {
				unanswered--
				answers = append(answers, runnerv1.ControlMessage{Run: run})
			}
		case message.Heartbeat != nil:
			if p.answerHeartbeat(message.Heartbeat.RunID) {
				answers = append(answers, runnerv1.ControlMessage{Cancel: &runnerv1.Cancel{RunID: message.Heartbeat.RunID}})
			}
		case message.Events != nil:
			ack := p.answerEvents(*message.Events)
			answers = append(answers, runnerv1.ControlMessage{Ack: &ack})
		case message.Completion != nil:
			ack, _ := p.answerCompletion(*message.Completion)
			answers = append(answers, runnerv1.ControlMessage{Ack: &ack})
		}
	}
	p.mu.Lock()
	for _, answer := range answers {
		p.sent = append(p.sent, answered{at: time.Now(), stream: exchangeStream, ControlMessage: answer})
	}
	p.mu.Unlock()
	return connect.NewResponse(&runnerv1.ExchangeResponse{Messages: answers}), nil
}

// cancel tells the runner on every open stream to stop a run.
func (p *plane) cancel(runID string) {
	p.mu.Lock()
	streams := make([]*stream, 0, len(p.live))
	for _, s := range p.live {
		streams = append(streams, s)
	}
	p.mu.Unlock()
	for _, s := range streams {
		_ = p.send(s, runnerv1.ControlMessage{Cancel: &runnerv1.Cancel{RunID: runID}})
	}
}

// await waits up to patience for done.
func (p *plane) await(what string, done func() bool) {
	p.t.Helper()
	p.awaitBy(time.Now().Add(patience), what, done)
}

// awaitBy waits until deadline for done.
func (p *plane) awaitBy(deadline time.Time, what string, done func() bool) {
	p.t.Helper()
	for !done() {
		if time.Now().After(deadline) {
			p.t.Fatalf("the runner did not %s in time", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// messages returns what the runner sent that match.
func (p *plane) messages(match func(received) bool) []received {
	p.mu.Lock()
	defer p.mu.Unlock()
	var found []received
	for _, message := range p.got {
		if match(message) {
			found = append(found, message)
		}
	}
	return found
}

// answers returns what the plane sent that match.
func (p *plane) answers(match func(answered) bool) []answered {
	p.mu.Lock()
	defer p.mu.Unlock()
	var found []answered
	for _, message := range p.sent {
		if match(message) {
			found = append(found, message)
		}
	}
	return found
}
