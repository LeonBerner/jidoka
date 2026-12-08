package agentrunner

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/runner"
)

const (
	callTimeout              = defaultRequestTimeout
	completeTimeout          = completeRequestTimeout
	defaultRetryInterval     = 2 * time.Second
	defaultRetryMaxBackoff   = 30 * time.Second
	defaultRetryTimeout      = 5 * time.Minute
	defaultEventRetryTimeout = 30 * time.Second
)

// Daemon asks the control plane for runs and runs what it is given, one run
// per slot.
type Daemon struct {
	config            config.Runner
	client            *Client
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
	// installed is the harnesses a local runner found on PATH at start, or
	// nil when it did not look.
	installed []string

	mu sync.Mutex
	// running holds the stop of each run the daemon executes, so a Cancel
	// from the control plane stops it.
	running map[string]context.CancelFunc
}

type harnessProber interface {
	ProbeHarnesses(ctx context.Context) ([]string, error)
}

type orphanSweeper interface {
	SweepOrphans(ctx context.Context, log io.Writer) error
}

func NewDaemon(runnerConfig config.Runner, executor Executor, log io.Writer) (*Daemon, error) {
	token, err := runnerConfig.Token()
	if err != nil {
		return nil, err
	}
	if log == nil {
		log = io.Discard
	}
	daemon := &Daemon{
		config:            runnerConfig,
		client:            NewClient(runnerConfig.ControlPlane, token),
		executor:          executor,
		log:               log,
		pollInterval:      2 * time.Second,
		heartbeatInterval: 30 * time.Second,
		eventInterval:     time.Second,
		retryInterval:     defaultRetryInterval,
		retryMaxBackoff:   defaultRetryMaxBackoff,
		retryTimeout:      defaultRetryTimeout,
		callTimeout:       callTimeout,
		completeTimeout:   completeTimeout,
		maxBackoff:        time.Minute,
	}
	// Steps on a local runner run the harnesses found on this PATH. A Docker
	// runner uses configured docker.harnesses or probes its image. A Kubernetes
	// runner's steps run in its cluster image, which it cannot see.
	switch {
	case runnerConfig.Local():
		daemon.installed = harness.Installed(exec.LookPath)
	case runnerConfig.Docker != nil && len(runnerConfig.Docker.Harnesses) > 0:
		daemon.installed = append([]string(nil), runnerConfig.Docker.Harnesses...)
	default:
		if prober, ok := executor.(harnessProber); ok {
			found, probeErr := prober.ProbeHarnesses(context.Background())
			if probeErr != nil {
				fmt.Fprintf(log, "jidoka: warning: could not probe harnesses: %v\n", probeErr)
			} else {
				daemon.installed = found
			}
		}
	}
	return daemon, nil
}

// InstalledHarnesses returns the harnesses discovered at startup and whether
// discovery ran. It returns (nil, false) for runners such as Kubernetes that
// cannot inspect their step environment.
func (d *Daemon) InstalledHarnesses() ([]string, bool) {
	if d.installed == nil {
		return nil, false
	}
	return append([]string(nil), d.installed...), true
}

// Run serves every slot until ctx ends. A slot asks for a run only when it is
// free, so the number of slots is the concurrency limit.
func (d *Daemon) Run(ctx context.Context) error {
	if ctx.Err() == nil {
		if sweeper, ok := d.executor.(orphanSweeper); ok {
			if err := sweeper.SweepOrphans(ctx, d.log); err != nil && ctx.Err() == nil {
				fmt.Fprintf(d.log, "jidoka: warning: could not sweep orphaned containers: %v\n", err)
			}
		}
	}
	hello := d.hello()
	reach := &transport{
		stream: newStream(d.client, hello, d.stop, d.log, d.config.Slots),
		poll:   &longPoll{client: d.client, hello: hello, stop: d.stop, timeout: d.callTimeoutOrDefault()},
		log:    d.log,
	}
	defer reach.stream.shutdown()
	d.link = reach
	var slots sync.WaitGroup
	for range d.config.Slots {
		slots.Go(func() { d.serveSlot(ctx) })
	}
	slots.Wait()
	return nil
}

// hello says what this runner is and what it can run.
func (d *Daemon) hello() runnerv1.Hello {
	return runnerv1.Hello{
		Harnesses: append(d.config.Harnesses(), d.installed...),
		Labels:    d.config.Labels,
		Probed:    d.installed != nil,
		Kind:      d.config.Kind(),
		Slots:     d.config.Slots,
	}
}

func (d *Daemon) serveSlot(ctx context.Context) {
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
func (d *Daemon) stop(runID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if stopRun, ok := d.running[runID]; ok {
		stopRun()
	}
}

// track lets stop reach a run until untrack.
func (d *Daemon) track(runID string, stopRun context.CancelFunc) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.running == nil {
		d.running = map[string]context.CancelFunc{}
	}
	d.running[runID] = stopRun
}

func (d *Daemon) untrack(runID string) {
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

// handle runs one request. Reporting outlives ctx, so a stopping runner still
// tells the control plane what happened.
func (d *Daemon) handle(ctx context.Context, request runnerv1.RunRequest) {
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
	stopEvents := d.streamRunEvents(leaseContext, request.RunID)
	result := d.executor.Execute(runContext, request)

	stopEvents()
	d.report(ctx, request.RunID, result)
	stopLease()
	<-heartbeats
	if err := os.RemoveAll(d.runDirectory(request.RunID)); err != nil {
		fmt.Fprintf(d.log, "jidoka: remove run %s: %v\n", request.RunID, err)
	}
}

// keepLease renews the lease. The control plane answers a heartbeat with a
// Cancel when the run should stop, which stop handles. A control plane it
// cannot reach changes nothing.
func (d *Daemon) keepLease(ctx context.Context, runID string) {
	ticker := time.NewTicker(d.heartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			call, cancel := context.WithTimeout(ctx, d.callTimeoutOrDefault())
			err := d.link.heartbeat(call, runID)
			cancel()
			if err != nil && ctx.Err() == nil {
				fmt.Fprintf(d.log, "jidoka: heartbeat run %s: %v\n", runID, err)
			}
		}
	}
}

func (d *Daemon) report(ctx context.Context, runID string, result runner.RunResult) {
	eventBudget := min(d.retryBudget(), defaultEventRetryTimeout)
	if err := d.retry(ctx, d.callTimeoutOrDefault(), eventBudget, func(call context.Context) error {
		return d.flushRunEvents(call, runID)
	}); err != nil {
		fmt.Fprintf(d.log, "jidoka: send events for run %s: %v\n", runID, err)
	}
	completion := runnerv1.Completion{
		RunID:       runID,
		State:       string(result.State),
		Report:      result.Report,
		Error:       result.Error,
		Stages:      result.Stages,
		Patch:       result.Patch,
		Ship:        result.Ship,
		FailedStep:  result.FailedStep,
		GateStep:    result.GateStep,
		GateDetails: result.GateDetails,
		Checkpoint:  result.Checkpoint,
		Triggers:    result.Triggers,
		Change:      result.Change,
	}
	completion.Tokens, completion.Cost = runnerv1.Totals(result.Stages)
	attemptTimeout := d.completionTimeout()
	if err := d.retry(ctx, attemptTimeout, d.retryBudget(), func(call context.Context) error {
		return d.link.complete(call, completion)
	}); err != nil {
		fmt.Fprintf(d.log, "jidoka: report run %s: %v\n", runID, err)
	}
}

func (d *Daemon) callTimeoutOrDefault() time.Duration {
	if d.callTimeout > 0 {
		return d.callTimeout
	}
	return callTimeout
}

func (d *Daemon) completionTimeout() time.Duration {
	if d.completeTimeout > 0 {
		return d.completeTimeout
	}
	return completeTimeout
}

func (d *Daemon) retryInitialInterval() time.Duration {
	if d.retryInterval > 0 {
		return d.retryInterval
	}
	return defaultRetryInterval
}

func (d *Daemon) retryBackoffCap() time.Duration {
	if d.retryMaxBackoff > 0 {
		return d.retryMaxBackoff
	}
	return defaultRetryMaxBackoff
}

func (d *Daemon) retryBudget() time.Duration {
	if d.retryTimeout > 0 {
		return d.retryTimeout
	}
	return defaultRetryTimeout
}

// retry repeats work while the control plane is unreachable, using exponential
// backoff with jitter within totalBudget (and optional retryMaxAttempts). Once
// ctx has ended it makes at most one attempt and gives up so the lease can
// expire and the runner slot is freed.
func (d *Daemon) retry(ctx context.Context, attemptTimeout, totalBudget time.Duration, work func(context.Context) error) error {
	deadline := time.Now().Add(totalBudget)
	backoff := d.retryInitialInterval()
	maxBackoff := max(d.retryBackoffCap(), backoff)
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
