// Package sdk is a runner's side of the runner protocol, docs/runner-protocol.md.
// Run says hello to the control plane, takes a run for each free slot, renews
// its lease, sends its events and reports how it ended. An Executor does the
// run itself. Jidoka's own runners are built on it, and so can another runner
// written in Go.
package sdk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// Config is what Run needs to reach a control plane and say what the runner is.
type Config struct {
	// ControlPlane is the control plane's base URL, such as http://127.0.0.1:7331.
	ControlPlane string
	// Token is the runner token sent with every call.
	Token string
	// Hello opens every stream and heads every exchange. Its Slots is how
	// many runs Run executes at once.
	Hello runnerv1.Hello
	// DataDirectory holds each run's spool at runs/<run id>/events.jsonl,
	// where the Executor appends the run's events. Run sends them, and
	// removes runs/<run id> once it has reported the run.
	DataDirectory string
	// Log receives a line for each thing an operator should know, such as a
	// refused token. Nil discards them.
	Log io.Writer
	// HeartbeatInterval and EventInterval are how often a running run's lease
	// is renewed and its new events are sent. Zero means the spec's 30
	// seconds and 1 second.
	HeartbeatInterval time.Duration
	EventInterval     time.Duration
}

// Executor carries out runs.
type Executor interface {
	// Execute runs one run and returns how it ended. Cancelling ctx stops it.
	// While it runs, it appends the run's events to the spool as JSON lines
	// of runnerv1.RunEvent, with sequences from 1; EventLog does that. Run
	// fills in the completion's RunID.
	Execute(ctx context.Context, run runnerv1.RunRequest) runnerv1.Completion
}

// Run serves every slot until ctx ends. A slot asks for a run only when it is
// free, so the number of slots is the concurrency limit. A run that is
// executing when ctx ends is stopped, and still reported.
func Run(ctx context.Context, config Config, executor Executor) error {
	switch {
	case config.ControlPlane == "":
		return errors.New("sdk: Config.ControlPlane is empty")
	case config.Hello.Slots < 1:
		return errors.New("sdk: Config.Hello.Slots must be at least 1")
	case !slices.Contains(config.Hello.Harnesses, runnerv1.StepsHarness):
		return fmt.Errorf("sdk: Config.Hello.Harnesses must include %q", runnerv1.StepsHarness)
	}
	newDaemon(config, executor).run(ctx)
	return nil
}

const (
	defaultHeartbeatInterval = 30 * time.Second
	defaultEventInterval     = time.Second
	defaultRetryTimeout      = 5 * time.Minute
	eventRetryTimeout        = 30 * time.Second
)

// daemon is one Run: its slots, the link they share and the runs they hold.
type daemon struct {
	client            *client
	hello             runnerv1.Hello
	dataDirectory     string
	link              link
	executor          Executor
	log               io.Writer
	pollInterval      time.Duration
	heartbeatInterval time.Duration
	eventInterval     time.Duration
	retryInterval     time.Duration
	retryMaxBackoff   time.Duration
	retryTimeout      time.Duration
	retryMaxAttempts  int
	// callTimeout bounds a heartbeat or a batch of events, and
	// completeTimeout a completion, which can take the control plane longer.
	callTimeout     time.Duration
	completeTimeout time.Duration
	// maxBackoff caps the wait between requests while the control plane
	// rejects the runner's token.
	maxBackoff time.Duration
	// rejected is set while the control plane rejects the runner's token, so
	// the slots explain it once rather than on every request.
	rejected atomic.Bool

	mu sync.Mutex
	// running holds the stop of each run the daemon executes, so a Cancel
	// from the control plane stops it.
	running map[string]context.CancelFunc
}

func newDaemon(config Config, executor Executor) *daemon {
	d := &daemon{
		client:            newClient(config.ControlPlane, config.Token),
		hello:             config.Hello,
		dataDirectory:     config.DataDirectory,
		executor:          executor,
		log:               config.Log,
		pollInterval:      2 * time.Second,
		heartbeatInterval: config.HeartbeatInterval,
		eventInterval:     config.EventInterval,
		retryInterval:     2 * time.Second,
		retryMaxBackoff:   30 * time.Second,
		retryTimeout:      defaultRetryTimeout,
		callTimeout:       defaultRequestTimeout,
		completeTimeout:   completeRequestTimeout,
		maxBackoff:        time.Minute,
	}
	if d.log == nil {
		d.log = io.Discard
	}
	if d.heartbeatInterval <= 0 {
		d.heartbeatInterval = defaultHeartbeatInterval
	}
	if d.eventInterval <= 0 {
		d.eventInterval = defaultEventInterval
	}
	return d
}

func (d *daemon) run(ctx context.Context) {
	reach := &transport{
		stream: newStream(d.client, d.hello, d.stop, d.log, d.hello.Slots),
		poll:   &longPoll{client: d.client, hello: d.hello, stop: d.stop, timeout: d.callTimeout},
		log:    d.log,
	}
	defer reach.stream.shutdown()
	d.link = reach
	var slots sync.WaitGroup
	for range d.hello.Slots {
		slots.Go(func() { d.serveSlot(ctx) })
	}
	slots.Wait()
}

func (d *daemon) serveSlot(ctx context.Context) {
	wait := d.pollInterval
	for ctx.Err() == nil {
		asked := time.Now()
		request, err := d.link.next(ctx)
		if rejectedToken(err) {
			if ctx.Err() == nil && !d.rejected.Swap(true) {
				fmt.Fprintf(d.log, "jidoka: the control plane at %s rejected this runner's token. It may be a different Jidoka on that address, or the token was revoked. Asking less often until it is accepted.\n", d.client.base)
			}
			wait = max(wait*2, d.pollInterval)
			if d.maxBackoff > 0 {
				wait = min(wait, d.maxBackoff)
			}
			sleep(ctx, wait)
			continue
		}
		wait = d.pollInterval
		if err == nil && d.rejected.Swap(false) {
			fmt.Fprintf(d.log, "jidoka: the control plane at %s accepted this runner's token again.\n", d.client.base)
		}
		if err != nil {
			if ctx.Err() == nil {
				fmt.Fprintf(d.log, "jidoka: asking the control plane for a run: %v\n", err)
			}
			sleep(ctx, d.pollInterval)
			continue
		}
		if request == nil {
			// A control plane that answers at once with nothing is not asked
			// again in a tight loop.
			sleep(ctx, d.pollInterval-time.Since(asked))
			continue
		}
		// The ID names this run's directories on the runner, so a run
		// without a valid one is never taken.
		if !runnerv1.ValidRunID(request.RunID) {
			fmt.Fprintf(d.log, "jidoka: the control plane sent a run with an invalid ID %q; ignoring it\n", request.RunID)
			sleep(ctx, d.pollInterval)
			continue
		}
		d.handle(ctx, *request)
	}
}

// stop stops a run the daemon executes, for a Cancel from the control plane.
// A run that already ended is left alone.
func (d *daemon) stop(runID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if stopRun, ok := d.running[runID]; ok {
		stopRun()
	}
}

// track lets stop reach a run until untrack.
func (d *daemon) track(runID string, stopRun context.CancelFunc) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.running == nil {
		d.running = map[string]context.CancelFunc{}
	}
	d.running[runID] = stopRun
}

func (d *daemon) untrack(runID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.running, runID)
}

func sleep(ctx context.Context, duration time.Duration) {
	if duration <= 0 {
		return
	}
	select {
	case <-ctx.Done():
	case <-time.After(duration):
	}
}

func (d *daemon) runDirectory(runID string) string {
	return filepath.Join(d.dataDirectory, "runs", runID)
}

// handle runs one request. Reporting outlives ctx, so a stopping runner still
// tells the control plane what happened.
func (d *daemon) handle(ctx context.Context, request runnerv1.RunRequest) {
	runContext, stopRun := context.WithCancel(ctx)
	defer stopRun()
	d.track(request.RunID, stopRun)
	defer d.untrack(request.RunID)
	leaseContext, stopLease := context.WithCancel(context.WithoutCancel(ctx))
	heartbeats := make(chan struct{})
	go func() {
		defer close(heartbeats)
		d.keepLease(leaseContext, request.RunID)
	}()
	events := d.spool(request.RunID)
	stopEvents := events.stream(leaseContext, d.eventInterval, d.callTimeout)
	completion := d.executor.Execute(runContext, request)
	completion.RunID = request.RunID

	stopEvents()
	d.report(ctx, events, completion)
	stopLease()
	<-heartbeats
	if err := os.RemoveAll(d.runDirectory(request.RunID)); err != nil {
		fmt.Fprintf(d.log, "jidoka: remove run %s: %v\n", request.RunID, err)
	}
}

// keepLease renews the lease. The control plane answers a heartbeat with a
// Cancel when the run should stop, which stop handles. A control plane it
// cannot reach changes nothing.
func (d *daemon) keepLease(ctx context.Context, runID string) {
	ticker := time.NewTicker(d.heartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			call, cancel := context.WithTimeout(ctx, d.callTimeout)
			err := d.link.heartbeat(call, runID)
			cancel()
			if err != nil && ctx.Err() == nil {
				fmt.Fprintf(d.log, "jidoka: heartbeat run %s: %v\n", runID, err)
			}
		}
	}
}

// report sends the run's last events, then its completion.
func (d *daemon) report(ctx context.Context, events *spool, completion runnerv1.Completion) {
	if err := d.retry(ctx, d.callTimeout, min(d.retryTimeout, eventRetryTimeout), events.flush); err != nil {
		fmt.Fprintf(d.log, "jidoka: send events for run %s: %v\n", completion.RunID, err)
	}
	if err := d.retry(ctx, d.completeTimeout, d.retryTimeout, func(call context.Context) error {
		return d.link.complete(call, completion)
	}); err != nil {
		fmt.Fprintf(d.log, "jidoka: report run %s: %v\n", completion.RunID, err)
	}
}

// retry repeats work while the control plane is unreachable, using exponential
// backoff with jitter within totalBudget (and optional retryMaxAttempts). Once
// ctx has ended it makes at most one attempt and gives up so the lease can
// expire and the runner slot is freed.
func (d *daemon) retry(ctx context.Context, attemptTimeout, totalBudget time.Duration, work func(context.Context) error) error {
	deadline := time.Now().Add(totalBudget)
	backoff := d.retryInterval
	maxBackoff := max(d.retryMaxBackoff, backoff)
	for attempt := 1; ; attempt++ {
		timeout := attemptTimeout
		if remaining := time.Until(deadline); remaining > 0 && remaining < timeout {
			timeout = remaining
		}
		call, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
		err := work(call)
		cancel()
		if err == nil || !retryable(err) || ctx.Err() != nil {
			return err
		}
		if d.retryMaxAttempts > 0 && attempt >= d.retryMaxAttempts {
			return err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return err
		}
		wait := jitteredBackoff(backoff)
		if wait >= remaining {
			return err
		}
		sleep(ctx, wait)
		if time.Until(deadline) <= 0 {
			return err
		}
		if backoff <= maxBackoff/2 {
			backoff *= 2
		} else {
			backoff = maxBackoff
		}
	}
}

// jitteredBackoff returns a duration in [backoff/2, backoff] to spread retries
// without collapsing delays to zero.
func jitteredBackoff(backoff time.Duration) time.Duration {
	if backoff <= 1 {
		return backoff
	}
	half := backoff / 2
	return half + time.Duration(rand.Int64N(int64(backoff-half)+1))
}
