package e2brunner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/githubapp"
	"github.com/LeonBerner/jidoka/internal/runner"
)

const (
	// setupAllowance is how long a run may take beyond its timeout to create
	// its sandbox and copy the request in. The sandbox's own E2B timeout is the
	// run's timeout plus this, so E2B kills a sandbox the runner forgot.
	setupAllowance = 2 * time.Minute
	cleanupTimeout = 30 * time.Second
	killAttempts   = 3
	// reattachLimit is how long a broken process stream is retried before the
	// run fails.
	reattachLimit  = 2 * time.Minute
	maxResultBytes = 1<<20 + 3*runnerv1.MaxPatchBytes
	maxStderrTail  = 4 << 10
	managedByKey   = "jidoka.managed-by"
	runnerIDKey    = "jidoka.runner-id"
	runIDKey       = "jidoka.run-id"
)

// Connector runs each run in its own E2B sandbox and kills the sandbox
// however the run ends.
type Connector struct {
	Config config.E2B
	// Env names the runner's environment variables that reach each run.
	Env []string
	// APIKey opens E2B's control API. It never enters a sandbox.
	APIKey string
	// RunnerID marks this runner's sandboxes, so a sweep removes only its own.
	RunnerID string
}

// RunnerID names the sandboxes of the runner whose data directory is
// dataDirectory. Every machine on an E2B team sees the same sandboxes, so the
// name covers the host as well as the directory.
func RunnerID(dataDirectory string) string {
	host, _ := os.Hostname()
	directory, err := filepath.Abs(dataDirectory)
	if err != nil {
		directory = filepath.Clean(dataDirectory)
	}
	sum := sha256.Sum256([]byte(host + "\x00" + directory))
	return hex.EncodeToString(sum[:12])
}

func (c Connector) api() api { return api{url: c.Config.APIURL, key: c.APIKey} }

// Execute runs request in a new sandbox and spools its events to
// dataDirectory/runs/<id>/events.jsonl as they happen.
func (c Connector) Execute(ctx context.Context, request runnerv1.RunRequest, dataDirectory string) runner.RunResult {
	failure := func(err error) runner.RunResult {
		return runner.RunResult{State: stateFor(ctx), Error: err.Error()}
	}
	if !runnerv1.ValidRunID(request.RunID) {
		return failure(fmt.Errorf("invalid run ID %q", request.RunID))
	}
	timeout := time.Duration(request.TimeoutMillis) * time.Millisecond
	if timeout <= 0 {
		timeout = time.Hour
	}
	// A sandbox cannot ask the control plane for a new GitHub App token
	// between steps, so the token it starts with must last the whole run.
	if runner.ExpiringToken(request) && timeout > githubapp.TokenLifetime {
		return failure(fmt.Errorf("the run timeout of %s is longer than the one GitHub App token an E2B run keeps, which lasts %s; set the pipeline's timeout or run_timeout to %s or less", timeout, githubapp.TokenLifetime, githubapp.TokenLifetime))
	}
	token, err := runner.RunToken(request, os.Getenv(config.GitHubTokenEnv))
	if err != nil {
		return failure(err)
	}
	if ctx.Err() != nil {
		return failure(ctx.Err())
	}
	lifetime := timeout + setupAllowance
	runContext, cancel := context.WithTimeout(ctx, lifetime)
	defer cancel()
	created, err := c.create(runContext, request.RunID, lifetime)
	if err != nil {
		result := interrupted(runContext, lifetime, fmt.Errorf("create an E2B sandbox: %w", err))
		// A create whose answer was lost can still have made the sandbox.
		return withCleanup(result, c.killRun(request.RunID))
	}
	run := &sandboxRun{envd: envd{url: c.Config.SandboxURL, sandbox: created}, request: request, lifetime: lifetime}
	result := run.execute(runContext, c.environment(token), dataDirectory)
	return withCleanup(result, c.kill(created.ID))
}

func (c Connector) create(ctx context.Context, runID string, lifetime time.Duration) (sandbox, error) {
	body := newSandbox{
		TemplateID: c.Config.Template,
		Timeout:    int(math.Ceil(lifetime.Seconds())),
		Metadata:   map[string]string{managedByKey: "jidoka", runnerIDKey: c.RunnerID, runIDKey: runID},
	}
	if len(c.Config.AllowedHosts) > 0 {
		body.Network = &network{DenyOut: []string{"0.0.0.0/0"}, AllowOut: c.Config.AllowedHosts}
	}
	return c.api().create(ctx, body)
}

// environment is what the process gets beyond the sandbox's own variables: a
// git that reads no config of the template's and never prompts, the run's
// token, and the runner's env. None of it is written to a file.
func (c Connector) environment(token string) map[string]string {
	environment := map[string]string{
		"GIT_CONFIG_GLOBAL":   "/dev/null",
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_TERMINAL_PROMPT": "0",
		"GH_TOKEN":            token,
	}
	for _, name := range c.Env {
		if name == "GH_TOKEN" || name == "GITHUB_TOKEN" {
			continue
		}
		if value := os.Getenv(name); value != "" {
			environment[name] = value
		}
	}
	return environment
}

// kill kills the sandbox, retrying a call that fails.
func (c Connector) kill(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	err := c.api().kill(ctx, id)
	for attempt := 1; err != nil && attempt < killAttempts && sleep(ctx, time.Second); attempt++ {
		err = c.api().kill(ctx, id)
	}
	if err != nil {
		return fmt.Errorf("E2B sandbox %s may still be running until its timeout: %w", id, err)
	}
	return nil
}

// sleep waits for wait, and reports false when ctx ends first.
func sleep(ctx context.Context, wait time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(wait):
		return true
	}
}

// killRun kills every sandbox made for the run.
func (c Connector) killRun(runID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	ids, err := c.api().list(ctx, map[string]string{managedByKey: "jidoka", runIDKey: runID})
	if err != nil {
		return fmt.Errorf("look for an E2B sandbox the failed create made: %w", err)
	}
	var errs []error
	for _, id := range ids {
		errs = append(errs, c.kill(id))
	}
	return errors.Join(errs...)
}

// SweepOrphans kills the sandboxes this runner left when it stopped without
// killing them, and only those.
func (c Connector) SweepOrphans(ctx context.Context, log io.Writer) ([]string, error) {
	if c.RunnerID == "" {
		return nil, nil
	}
	listContext, cancel := context.WithTimeout(ctx, cleanupTimeout)
	defer cancel()
	ids, err := c.api().list(listContext, map[string]string{managedByKey: "jidoka", runnerIDKey: c.RunnerID})
	if err != nil {
		return nil, fmt.Errorf("list orphaned E2B sandboxes: %w", err)
	}
	var killed []string
	var errs []error
	for _, id := range ids {
		if err := c.kill(id); err != nil {
			errs = append(errs, err)
			continue
		}
		killed = append(killed, id)
		fmt.Fprintf(log, "jidoka: removed orphaned E2B sandbox %s\n", id)
	}
	return killed, errors.Join(errs...)
}

// sandboxRun is one run in its sandbox.
type sandboxRun struct {
	envd
	request  runnerv1.RunRequest
	lifetime time.Duration
	spool    *runner.Spool
	stderr   []byte
}

// execute copies the request in, runs jidoka inside e2b, follows it to its
// end and reads its result.
func (r *sandboxRun) execute(ctx context.Context, environment map[string]string, dataDirectory string) runner.RunResult {
	stored := r.request
	stored.ForgeToken = ""
	body, err := json.Marshal(stored)
	if err != nil {
		return interrupted(ctx, r.lifetime, fmt.Errorf("encode the run request: %w", err))
	}
	if err := r.upload(ctx, Directory+"/request.json", body); err != nil {
		return interrupted(ctx, r.lifetime, fmt.Errorf("copy the run request into the sandbox: %w", err))
	}
	if r.spool, err = runner.OpenSpool(filepath.Join(dataDirectory, "runs", r.request.RunID, "events.jsonl")); err != nil {
		return interrupted(ctx, r.lifetime, err)
	}
	defer r.spool.Close()
	stream, err := r.start(ctx, processConfig{Cmd: "jidoka", Args: []string{"inside", "e2b"}, Envs: environment, Cwd: Directory}, r.request.RunID)
	if err != nil {
		return interrupted(ctx, r.lifetime, fmt.Errorf("start jidoka inside e2b: %w", err))
	}
	end, err := r.follow(ctx, stream)
	if err != nil {
		return interrupted(ctx, r.lifetime, err)
	}
	if r.spool.Behind() {
		r.catchUp(ctx)
	}
	var result runner.RunResult
	if body, err = r.download(ctx, Directory+"/result.json", maxResultBytes); err == nil {
		err = json.Unmarshal(body, &result)
	}
	if err != nil {
		return interrupted(ctx, r.lifetime, r.noResult(err, end))
	}
	return result
}

// follow reads the process's events into the spool until the process ends,
// and connects again when the stream breaks. It returns the process's end, or
// nil when the process ended while no stream was open.
func (r *sandboxRun) follow(ctx context.Context, stream *processStream) (*processEnd, error) {
	reattached := false
	for {
		end, err := r.read(stream)
		stream.close()
		var failed *rpcError
		switch {
		case end != nil:
			return end, nil
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case errors.As(err, &failed) && failed.Code == "not_found" && reattached:
			return nil, nil
		case errors.As(err, &failed):
			return nil, fmt.Errorf("jidoka inside e2b: %w", err)
		}
		r.spool.Restart()
		if stream, err = r.reattach(ctx); err != nil {
			return nil, err
		}
		reattached = true
		r.catchUp(ctx)
	}
}

// read copies the stream's events until the process ends or the stream does.
func (r *sandboxRun) read(stream *processStream) (*processEnd, error) {
	for {
		event, err := stream.next()
		switch {
		case err != nil:
			return nil, err
		case event.Data != nil:
			_, _ = r.spool.Write(event.Data.Stdout)
			r.stderr = append(r.stderr, event.Data.Stderr...)
			if len(r.stderr) > maxStderrTail {
				r.stderr = r.stderr[len(r.stderr)-maxStderrTail:]
			}
		case event.End != nil:
			return event.End, nil
		}
	}
}

// reattach connects to the process again by its tag, with backoff, until
// reattachLimit passes.
func (r *sandboxRun) reattach(ctx context.Context) (*processStream, error) {
	giveUp := time.Now().Add(reattachLimit)
	delay := 100 * time.Millisecond
	for {
		stream, err := r.connect(ctx, r.request.RunID)
		if err == nil {
			return stream, nil
		}
		if time.Now().After(giveUp) {
			return nil, fmt.Errorf("lost the process in the E2B sandbox: %w", err)
		}
		if !sleep(ctx, delay) {
			return nil, ctx.Err()
		}
		delay = min(2*delay, 5*time.Second)
	}
}

// catchUp spools the events the stream lost from the event log in the
// sandbox. A failed read leaves the spool behind for the next one.
func (r *sandboxRun) catchUp(ctx context.Context) {
	if log, err := r.download(ctx, Directory+"/runtime/runs/"+r.request.RunID+"/events.jsonl", runner.MaxEventLogBytes+runner.MaxEventLineBytes); err == nil {
		r.spool.CatchUp(log)
	}
}

// noResult explains a run that left no result: why, how the process ended,
// and the end of what it printed to stderr.
func (r *sandboxRun) noResult(err error, end *processEnd) error {
	parts := []string{"read the run's result: " + err.Error()}
	if end != nil {
		parts = append(parts, strings.TrimSpace("jidoka inside e2b ended with "+end.Status+" "+end.Error))
	}
	if tail := strings.TrimSpace(string(r.stderr)); tail != "" {
		parts = append(parts, tail)
	}
	return errors.New(strings.Join(parts, ": "))
}

// interrupted is the result of a run that stopped with err, or that ctx
// cancelled or timed out.
func interrupted(ctx context.Context, lifetime time.Duration, err error) runner.RunResult {
	switch state := stateFor(ctx); state {
	case runner.StateCancelled:
		return runner.RunResult{State: state, Error: "run cancelled"}
	case runner.StateTimedOut:
		return runner.RunResult{State: state, Error: fmt.Sprintf("the E2B run exceeded its timeout of %s", lifetime)}
	}
	return runner.RunResult{State: runner.StateFailed, Error: err.Error()}
}

func stateFor(ctx context.Context) runner.State {
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return runner.StateCancelled
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return runner.StateTimedOut
	}
	return runner.StateFailed
}

// withCleanup adds a failed cleanup to the result's error.
func withCleanup(result runner.RunResult, err error) runner.RunResult {
	if err != nil {
		result.Error = strings.TrimSpace(result.Error + " " + err.Error())
	}
	return result
}
