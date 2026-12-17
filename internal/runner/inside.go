package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/egress"
)

// MaxRequestBytes bounds the request.json a connector hands into a sandbox: 4 MiB of factory
// files plus a 4 MiB raw checkpoint (~5.33 MiB base64 in JSON) and headroom, safely below the
// runner SDK's 32 MiB response cap.
const MaxRequestBytes = 16 << 20

// MaxResultBytes bounds the result.json a connector reads back from a sandbox, which can carry a
// saved patch and a failure checkpoint, base64 in JSON, besides the rest.
const MaxResultBytes = 1<<20 + 3*runnerv1.MaxPatchBytes

var ErrOutputLimit = errors.New("sandbox output limit exceeded")

// LimitedWriter takes the first Remaining bytes written to it and refuses every later write, so
// a connector reads a bounded amount from the command that reaches its sandbox. Exceeded says it
// refused one, even when the command then failed or died of a broken pipe.
type LimitedWriter struct {
	Writer    io.Writer
	Remaining int
	Exceeded  bool
}

func (w *LimitedWriter) Write(p []byte) (int, error) {
	if w.Exceeded || len(p) > w.Remaining {
		w.Exceeded = true
		return 0, ErrOutputLimit
	}
	n, err := w.Writer.Write(p)
	w.Remaining -= n
	return n, err
}

func ReadRequest(path string) (runnerv1.RunRequest, error) {
	file, err := os.Open(path)
	if err != nil {
		return runnerv1.RunRequest{}, fmt.Errorf("read sandbox request: %w", err)
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, MaxRequestBytes+1))
	if err != nil {
		return runnerv1.RunRequest{}, fmt.Errorf("read sandbox request: %w", err)
	}
	if len(body) > MaxRequestBytes {
		return runnerv1.RunRequest{}, errors.New("sandbox request exceeds size limit")
	}
	var request runnerv1.RunRequest
	if err := json.Unmarshal(body, &request); err != nil {
		return runnerv1.RunRequest{}, fmt.Errorf("decode sandbox request: %w", err)
	}
	return request, nil
}

// WriteResult writes result to path as JSON through a temporary file it
// renames, so whoever reads path sees the whole result or none of it.
func WriteResult(path string, result RunResult) error {
	body, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("encode sandbox result: %w", err)
	}
	temporary := path + ".tmp"
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("create sandbox result: %w", err)
	}
	_, writeErr := file.Write(body)
	syncErr := file.Sync()
	closeErr := file.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		_ = os.Remove(temporary)
		return fmt.Errorf("write sandbox result: %w", err)
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return fmt.Errorf("publish sandbox result: %w", err)
	}
	return nil
}

// AccessEnv carries a run's egress.Access, as JSON, from the runner into its container. No step
// gets it: PrepareWorkspace turns it into the variables tools read.
const AccessEnv = "JIDOKA_EGRESS"

// WarmEnv carries a run's WarmStart.Line from the runner into its container or sandbox, where
// RunInside shows it. No step gets it.
const WarmEnv = "JIDOKA_WARM"

// ReadTokensEnv carries what stands in for the token of each repository in the
// request's Read, one to a line in its order, from the runner into its container
// or sandbox. No step gets it: PrepareWorkspace gives each a variable of its own.
const ReadTokensEnv = "JIDOKA_READ_TOKENS"

// RunInside runs request inside a container sandbox: its workspace in root, its private home in
// home and its event log under runtime. The steps get the container's environment and, without a
// token of the run's own, its GH_TOKEN. A run that names no repository needs no token, such as
// the setup of a warm workspace.
func RunInside(ctx context.Context, request runnerv1.RunRequest, root, home, runtime string) RunResult {
	failure := func(err error) RunResult {
		state := StateFailed
		if ctx.Err() != nil {
			state = StateCancelled
		}
		return RunResult{State: state, Error: err.Error()}
	}
	var token string
	var read []string
	if request.Repository != "" {
		if passed := os.Getenv(ReadTokensEnv); passed != "" {
			tokens := strings.Split(passed, "\n")
			if len(tokens) != len(request.Read) {
				return failure(fmt.Errorf("%s holds %d tokens for the %d repositories the run may read", ReadTokensEnv, len(tokens), len(request.Read)))
			}
			request.Read = slices.Clone(request.Read)
			for index := range request.Read {
				request.Read[index].Token = tokens[index]
			}
		}
		var err error
		if token, read, err = RunTokens(request, os.Getenv("GH_TOKEN")); err != nil {
			return failure(err)
		}
	}
	access, err := insideAccess()
	if err != nil {
		return failure(err)
	}
	workspace, err := PrepareWorkspace(WorkspaceOptions{
		Access:      access,
		Request:     request,
		Root:        root,
		GitHubToken: token,
		ReadTokens:  read,
		Environment: insideEnvironment(os.Environ()),
		Home:        home,
	})
	if err != nil {
		return failure(err)
	}
	workspace.Warm = os.Getenv(WarmEnv)
	return RunSteps(ctx, request, workspace, runtime)
}

// insideAccess returns nil when AccessEnv is not set.
func insideAccess() (*egress.Access, error) {
	encoded := os.Getenv(AccessEnv)
	if encoded == "" {
		return nil, nil
	}
	var access egress.Access
	if err := json.Unmarshal([]byte(encoded), &access); err != nil {
		return nil, fmt.Errorf("read %s: %w", AccessEnv, err)
	}
	return &access, nil
}

// insideEnvironment is the container's environment, less what PrepareWorkspace sets itself, the
// Kubernetes service addresses, WarmEnv, AccessEnv and ReadTokensEnv. Every variable of a Kubernetes Secret reaches the
// steps.
func insideEnvironment(environ []string) []string {
	kept := []string{}
	for _, entry := range sanitizedEnvironment(environ) {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "KUBERNETES_") || slices.Contains([]string{"HOME", "GH_TOKEN", "GITHUB_TOKEN", WarmEnv, AccessEnv, ReadTokensEnv}, name) {
			continue
		}
		kept = append(kept, entry)
	}
	return kept
}
