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
	"syscall"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/egress"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/forgeauth"
)

// MaxRequestBytes bounds the request.json a connector hands into a sandbox. It holds 4 MiB of
// factory files plus a 4 MiB raw checkpoint (about 5.33 MiB base64 in JSON) and headroom. It
// stays well below the runner SDK's 32 MiB response cap.
const MaxRequestBytes = 16 << 20

// MaxResultBytes bounds the result.json a connector reads back from a sandbox. Besides the rest,
// the result can carry a saved patch and a failure checkpoint, base64 in JSON.
const MaxResultBytes = 1<<20 + 3*runnerv1.MaxPatchBytes

var ErrOutputLimit = errors.New("sandbox output limit exceeded")

// Exceeded says that the writer refused a write, even when the command then
// failed or died of a broken pipe.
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

// WriteResult writes the result whole or not at all, signed with the key of the run.
func WriteResult(path string, key ResultKey, result runnerv1.Completion) error {
	body, err := key.Seal(result)
	if err != nil {
		return err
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

const AccessEnv = "TSUNE_EGRESS"

const WarmEnv = "TSUNE_WARM"

const ReadTokensEnv = "TSUNE_READ_TOKENS"

// ContainerEnvironment is what every container of a run starts with, whatever
// starts it. It holds no secret.
func ContainerEnvironment(home string) []string {
	return []string{
		"HOME=" + home,
		"CODEX_HOME=" + home + "/.codex",
		"TMPDIR=/tmp",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		// A container lives for one run, so an agent in it must not update itself
		// or report in.
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"DISABLE_AUTOUPDATER=1",
	}
}

const otherImage = "the runner and its image have different versions of Tsune, so the image cannot run the steps. Use the runner image of the same release as the runner"

func RunInside(ctx context.Context, request runnerv1.RunRequest, root, home, runtime string) runnerv1.Completion {
	var tokens Tokens
	if request.Repository != "" {
		// The runner outside resolved the agents' token, its own
		// TSUNE_READ_TOKEN included, and passed what stands in for it.
		if passed := os.Getenv(forgeauth.AgentTokenEnv); passed != "" {
			request.AgentToken = passed
		}
		if passed := os.Getenv(ReadTokensEnv); passed != "" {
			tokens := strings.Split(passed, "\n")
			if len(tokens) != len(request.Read) {
				return Ended(ctx, fmt.Errorf("%s holds %d tokens for the %d repositories the run may read", ReadTokensEnv, len(tokens), len(request.Read)))
			}
			request.Read = slices.Clone(request.Read)
			for index := range request.Read {
				request.Read[index].Token = tokens[index]
			}
		}
		var err error
		if tokens, err = RunTokens(request, insideToken); err != nil {
			return Ended(ctx, err)
		}
	}
	access, err := insideAccess()
	if err != nil {
		return Ended(ctx, err)
	}
	workspace, err := PrepareWorkspace(WorkspaceOptions{
		Access:      access,
		Request:     request,
		Root:        root,
		GitHubToken: tokens.Forge,
		AgentToken:  tokens.Agent,
		ReadTokens:  tokens.Read,
		Environment: insideEnvironment(os.Environ()),
		Home:        home,
	})
	if err != nil {
		return Ended(ctx, err)
	}
	workspace.Warm = os.Getenv(WarmEnv)
	if os.Getpid() == 1 {
		workspace.EndStrays = endStrays
	}
	if len(request.Steps) == 0 {
		return Ended(ctx, errors.New(otherImage))
	}
	return RunSteps(ctx, request, workspace, runtime)
}

// FromImage explains the answer of an image with an older Tsune, which finds no
// steps in a request.
func FromImage(request runnerv1.RunRequest, result runnerv1.Completion) runnerv1.Completion {
	if result.Error == noSteps && len(request.Steps) > 0 {
		result.Error = otherImage
	}
	return result
}

// FirstProcess checks that the runner is the first process of its container,
// as RunInside needs it to be to end what the steps leave running.
func FirstProcess() error {
	if os.Getpid() != 1 {
		return errors.New("tsune inside must be the first process of its container; do not start the container with an init process")
	}
	return nil
}

// The first process of a PID namespace sends kill(-1) to every other process
// in it, and to nothing outside it.
func endStrays() error {
	if err := FirstProcess(); err != nil {
		return err
	}
	if err := syscall.Kill(-1, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

// The container's own TSUNE_READ_TOKEN is no agents' token: the runner outside
// passes that as forgeauth.AgentTokenEnv.
func insideToken(name string) string {
	if name == forge.GitHubTokenEnv {
		return os.Getenv(name)
	}
	return ""
}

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

// Every variable of a Kubernetes Secret reaches the steps.
func insideEnvironment(environ []string) []string {
	kept := []string{}
	for _, entry := range sanitizedEnvironment(environ) {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "KUBERNETES_") || slices.Contains([]string{"HOME", "GH_TOKEN", "GITHUB_TOKEN", forgeauth.AgentTokenEnv, WarmEnv, AccessEnv, ReadTokensEnv}, name) {
			continue
		}
		kept = append(kept, entry)
	}
	return kept
}
