// Package rexrunner runs each run in a session of a Rex server, on the host that has a free slot.
package rexrunner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/githubapp"
	"github.com/LeonBerner/jidoka/internal/runner"
)

type timing struct {
	poll     time.Duration
	handover time.Duration
	settle   time.Duration
	// alive is how often the host hears from the runner, and away is how long the runner waits for
	// a host that does not answer.
	alive, away time.Duration
	// silence is after how long without the runner a host stops its steps, and must be shorter than
	// the lease of a run.
	silence   time.Duration
	allowance time.Duration
}

var defaultTiming = timing{
	poll: time.Second, handover: time.Minute, settle: 15 * time.Second,
	alive: 30 * time.Second, away: 3 * time.Minute, silence: 5 * time.Minute, allowance: 2 * time.Minute,
}

const goneEvery = 5

type Connector struct {
	hosts         *hosts
	dataDirectory string
	getenv        func(string) string
	log           io.Writer
	timing        timing
}

func New(rex config.Rex, dataDirectory string, log io.Writer) (*Connector, error) {
	program, err := exec.LookPath("rex")
	if err != nil {
		return nil, fmt.Errorf("a Rex runner needs the rex command: %w", err)
	}
	var found []*host
	for _, each := range rex.Hosts {
		found = append(found, &host{RexHost: each, server: command{program: program, address: each.Server}})
	}
	return &Connector{hosts: &hosts{all: found}, dataDirectory: dataDirectory, getenv: os.Getenv, log: log, timing: defaultTiming}, nil
}

// The control plane starts a run again when its runner cancelled it and nobody asked for that.
func lost(err error) runner.RunResult {
	return runner.RunResult{State: runner.StateCancelled, Error: err.Error()}
}

func (c *Connector) Execute(ctx context.Context, request runnerv1.RunRequest) runner.RunResult {
	failure := func(err error) runner.RunResult {
		return runner.RunResult{State: runner.EndedState(ctx), Error: err.Error()}
	}
	if !runnerv1.ValidRunID(request.RunID) {
		return failure(fmt.Errorf("invalid run ID %q", request.RunID))
	}
	timeout := time.Duration(request.TimeoutMillis) * time.Millisecond
	if timeout <= 0 {
		return failure(errors.New("the run has no timeout"))
	}
	if err := runner.CheckTokenLasts(request, timeout, "a Rex run"); err != nil {
		return failure(err)
	}
	tokens, err := runner.RunTokens(request, c.getenv)
	if err != nil {
		return failure(err)
	}
	placing, cancel := ctx, context.CancelFunc(func() {})
	if runner.ExpiringToken(request) {
		placing, cancel = context.WithTimeout(ctx, max(githubapp.TokenLifetime-timeout, time.Minute))
	}
	defer cancel()
	chosen, err := c.hosts.take(placing, c.timing.poll, func(err error) {
		fmt.Fprintf(c.log, "jidoka: run %s waits: %v\n", request.RunID, err)
	})
	if err != nil {
		return lost(err)
	}
	defer c.hosts.giveBack(chosen)
	fmt.Fprintf(c.log, "jidoka: run %s goes to %s\n", request.RunID, chosen.Name)

	work := filepath.Join(c.dataDirectory, "work", request.RunID)
	defer func() { _ = runner.RemoveAll(work) }()
	r := &remoteRun{connector: c, host: chosen, request: request, work: work, key: runner.NewResultKey(), deadline: time.Now().Add(timeout + c.timing.allowance)}
	started, err := r.start(ctx, tokens)
	defer r.close()
	if err != nil {
		if !started {
			err = fmt.Errorf("start the run on %s: %w", chosen.Name, err)
			if errors.Is(err, errAway) || errors.Is(err, errStopped) || errors.Is(err, errRestarted) {
				return lost(err)
			}
			return failure(err)
		}
		fmt.Fprintf(c.log, "jidoka: warning: run %s: %v\n", request.RunID, err)
	}
	return r.follow(ctx)
}

type remoteRun struct {
	connector *Connector
	host      *host
	request   runnerv1.RunRequest
	work      string
	key       runner.ResultKey
	tab       tab
	deadline  time.Time
	parts     int
	told      int
	// answered is the last time the host heard the runner for sure, and tried is the last time it
	// perhaps did.
	answered, tried time.Time
}

// wallNow has no monotonic clock, because that clock stops while a computer sleeps.
func wallNow() time.Time { return time.Now().Round(0) }

func (r *remoteRun) remote(name string) string { return exchangeName(r.request.RunID) + "/" + name }

// A tab without its handover never starts a step, so an error before that leaves nothing to wait for.
func (r *remoteRun) start(ctx context.Context, tokens runner.Tokens) (started bool, err error) {
	sockets, err := r.host.server.Sockets(ctx)
	if err != nil {
		return false, err
	}
	line, err := Handover{Key: r.key, Tokens: tokens, Sockets: sockets, Silence: r.connector.timing.silence}.line()
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(r.work, 0o700); err != nil {
		return false, err
	}
	body, err := json.Marshal(r.request.WithoutTokens())
	if err != nil {
		return false, err
	}
	local := filepath.Join(r.work, requestFile)
	if err := os.WriteFile(local, body, 0o600); err != nil {
		return false, err
	}
	r.tab, err = r.host.server.Open(ctx, "jidoka-"+r.request.JobID, []string{r.host.Program, "--config", r.host.Config, "runner", "rex-host", r.request.RunID})
	if err != nil {
		return false, err
	}
	if err := r.connector.remember(r.request.RunID, r.tab); err != nil {
		return false, err
	}
	if err := r.awaitHiddenInput(ctx); err != nil {
		return false, err
	}
	if err := r.host.server.Put(ctx, r.tab, local, r.remote(requestFile)); err != nil {
		return false, err
	}
	// After a restart a shell is in the tab, which also hides its input but would show the handover.
	if err := r.sameServer(ctx); err != nil {
		return false, err
	}
	err = r.host.server.Type(ctx, r.tab, line)
	r.answered, r.tried = wallNow(), wallNow()
	return true, err
}

func (r *remoteRun) awaitHiddenInput(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, r.connector.timing.handover)
	defer cancel()
	for {
		hidden, err := r.host.server.HidesInput(ctx, r.tab)
		if hidden && err == nil {
			return nil
		}
		if ended, endedErr := r.host.server.Ended(ctx, r.tab); ended && endedErr == nil {
			return r.screenError(ctx)
		}
		if !pause(ctx, r.connector.timing.poll/4) {
			return errors.Join(errors.New("the tab did not ask for its handover"), err)
		}
	}
}

func (r *remoteRun) screenError(ctx context.Context) error {
	text, _ := r.host.server.Screen(ctx, r.tab)
	lines := strings.Split(strings.TrimSpace(plain(text)), "\n")
	return fmt.Errorf("jidoka did not start there: %s", truncate(lines[len(lines)-1], 400))
}

func (r *remoteRun) follow(ctx context.Context) runner.RunResult {
	// Activity is a display aid, so a spool that cannot open never fails the run.
	spool, err := runner.OpenSpool(filepath.Join(r.connector.dataDirectory, "runs", r.request.RunID, "events.jsonl"))
	if err == nil {
		defer spool.Close()
	}
	for round := 1; ; round++ {
		result, err := r.fetchResult(ctx)
		r.fetchEvents(ctx, spool)
		if err == nil {
			return result
		}
		if ctx.Err() != nil {
			return r.stop(ctx, spool, "run cancelled")
		}
		if errors.Is(err, errStopped) || round%goneEvery == 0 {
			if gone := r.gone(ctx); gone != nil {
				return r.lastLook(ctx, spool, gone)
			}
		}
		r.tellAlive(ctx)
		switch now := wallNow(); {
		case now.Sub(r.answered) > r.connector.timing.away:
			return r.stop(ctx, spool, r.host.Name+" does not answer")
		case now.After(r.deadline):
			return r.stop(ctx, spool, "the run on "+r.host.Name+" gave no result within its timeout")
		}
		pause(ctx, r.connector.timing.poll)
	}
}

func (r *remoteRun) tellAlive(ctx context.Context) {
	if wallNow().Sub(r.tried) < r.connector.timing.alive {
		return
	}
	r.told++
	err := r.tell(ctx, aliveFile, strconv.Itoa(r.told))
	r.tried = wallNow()
	if err == nil {
		r.answered = r.tried
	}
}

func (r *remoteRun) tell(ctx context.Context, name, body string) error {
	local := filepath.Join(r.work, name)
	if err := os.WriteFile(local, []byte(body), 0o600); err != nil {
		return err
	}
	return r.host.server.Put(ctx, r.tab, local, r.remote(name))
}

func (r *remoteRun) gone(ctx context.Context) error {
	err := r.sameServer(ctx)
	switch {
	case errors.Is(err, errStopped), errors.Is(err, errRestarted):
		return fmt.Errorf("lost %s: %w", r.host.Name, err)
	case err != nil:
		return nil
	}
	ended, err := r.host.server.Ended(ctx, r.tab)
	switch {
	case errors.Is(err, errNotFound):
		return fmt.Errorf("somebody closed the tab of the run on %s", r.host.Name)
	case err == nil && ended:
		return fmt.Errorf("the run on %s ended without a result", r.host.Name)
	}
	return nil
}

func (r *remoteRun) sameServer(ctx context.Context) error {
	instance, err := r.host.server.Instance(ctx)
	if err == nil && instance != r.tab.Instance {
		return errRestarted
	}
	return err
}

func (r *remoteRun) lastLook(ctx context.Context, spool *runner.Spool, gone error) runner.RunResult {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.connector.timing.settle)
	defer cancel()
	for {
		if result, err := r.fetchResult(ctx); err == nil {
			r.fetchEvents(ctx, spool)
			return result
		}
		if !pause(ctx, r.connector.timing.poll) {
			fmt.Fprintf(r.connector.log, "jidoka: run %s is lost: %v\n", r.request.RunID, gone)
			return lost(gone)
		}
	}
}

// stop returns only when the host stopped the steps, or heard nothing for so long that it did. The
// steps of a run that ended too early could still push beside the next run.
func (r *remoteRun) stop(ctx context.Context, spool *runner.Spool, reason string) runner.RunResult {
	ctx = context.WithoutCancel(ctx)
	quiet := r.tried.Add(r.connector.timing.silence + r.connector.timing.settle)
	fmt.Fprintf(r.connector.log, "jidoka: stopping run %s on %s: %s\n", r.request.RunID, r.host.Name, reason)
	interrupted := false
	for {
		if result, err := r.fetchResult(ctx); err == nil {
			r.fetchEvents(ctx, spool)
			return result
		}
		if gone := r.gone(ctx); gone != nil {
			return r.lastLook(ctx, spool, gone)
		}
		if !interrupted {
			interrupted = r.host.server.Interrupt(ctx, r.tab) == nil
		}
		if wallNow().After(quiet) {
			return lost(errors.New(reason))
		}
		pause(ctx, r.connector.timing.poll)
	}
}

func (r *remoteRun) fetch(ctx context.Context, name string, limit int64) ([]byte, error) {
	fetched := filepath.Join(r.work, "from-host")
	if err := os.MkdirAll(fetched, 0o700); err != nil {
		return nil, err
	}
	if err := r.host.server.Get(ctx, r.tab, r.remote(name), fetched+string(filepath.Separator)); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(fetched)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	local := filepath.Base(name)
	defer func() { _ = root.Remove(local) }()
	return runner.ReadRegular(root, local, limit)
}

func (r *remoteRun) fetchResult(ctx context.Context) (runner.RunResult, error) {
	body, err := r.fetch(ctx, resultFile, runner.MaxResultBytes)
	if err != nil {
		return runner.RunResult{}, err
	}
	return runner.OpenResult(body, r.key)
}

func (r *remoteRun) fetchEvents(ctx context.Context, spool *runner.Spool) {
	if spool == nil {
		return
	}
	for {
		body, err := r.fetch(ctx, eventsPart(r.parts+1), runner.MaxEventLogBytes)
		if err != nil {
			return
		}
		_, _ = spool.Write(body)
		r.parts++
	}
}

func (r *remoteRun) close() {
	if r.tab.Session == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.connector.timing.settle)
	defer cancel()
	err := r.sameServer(ctx)
	if err == nil {
		err = r.tell(ctx, fetchedFile, "")
	}
	if err != nil {
		fmt.Fprintf(r.connector.log, "jidoka: warning: run %s keeps its files on %s for now: %v\n", r.request.RunID, r.host.Name, err)
	}
	waits := err == nil
	for waits {
		if ended, err := r.host.server.Ended(ctx, r.tab); ended || err != nil {
			break
		}
		if !pause(ctx, r.connector.timing.poll/4) {
			break
		}
	}
	if err := r.host.server.Close(ctx, r.tab); err != nil && !errors.Is(err, errNotFound) && !errors.Is(err, errStopped) {
		fmt.Fprintf(r.connector.log, "jidoka: warning: could not close the tab of run %s on %s: %v\n", r.request.RunID, r.host.Name, err)
		return
	}
	r.connector.forget(r.request.RunID)
}

func pause(ctx context.Context, wait time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(wait):
		return true
	}
}
