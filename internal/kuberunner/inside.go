// Package kuberunner runs the steps of one job per Kubernetes Job.
package kuberunner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/egress"
	"github.com/LeonBerner/jidoka/internal/runner"
)

const MaxLog = 10 << 20

// SourceDirectory holds the workspace. The emptyDir mount above it is
// root-owned, so the non-root init container creates this child.
const SourceDirectory = "/source/repository"

const HomeDirectory = "/home/agent"

// The connector sends the request to the init container without the run's GitHub
// token.
func Receive(input io.Reader, directory string) error {
	body, err := io.ReadAll(io.LimitReader(input, runner.MaxRequestBytes+1))
	if err != nil {
		return err
	}
	if len(body) > runner.MaxRequestBytes || !json.Valid(body) {
		return errors.New("invalid sandbox request")
	}
	file, err := os.OpenFile(filepath.Join(directory, "request.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(body)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, "ready"), []byte("ready"), 0o600)
}

// tokenFile holds the run's forge tokens, one to a line, which the connector
// sends to the agent container once it starts: podTokens. An empty line means the
// Secret's GH_TOKEN applies.
const tokenFile = "token"

// podTokens are the run's forge token and the token of each repository it may
// read, in the request's order.
func podTokens(request runnerv1.RunRequest) string {
	tokens := []string{request.ForgeToken}
	for _, each := range request.Read {
		tokens = append(tokens, each.Token)
	}
	return strings.Join(tokens, "\n")
}

// withPodTokens is the request with the tokens podTokens wrote.
func withPodTokens(request runnerv1.RunRequest, body string) (runnerv1.RunRequest, error) {
	tokens := strings.Split(body, "\n")
	if len(tokens) != len(request.Read)+1 {
		return request, fmt.Errorf("the run got %d tokens for its repository and the %d it may read", len(tokens), len(request.Read))
	}
	request.ForgeToken = strings.TrimSpace(tokens[0])
	request.Read = slices.Clone(request.Read)
	for index := range request.Read {
		request.Read[index].Token = strings.TrimSpace(tokens[index+1])
	}
	return request, nil
}

// ReceiveToken stores the run's forge tokens sent on stdin. It writes a new
// file and renames it, so a retried send replaces the first.
func ReceiveToken(input io.Reader, directory string) error {
	body, err := io.ReadAll(io.LimitReader(input, 4097))
	if err != nil {
		return err
	}
	if len(body) > 4096 {
		return errors.New("invalid sandbox token")
	}
	temporary, err := os.CreateTemp(directory, ".token-*")
	if err != nil {
		return err
	}
	_, writeErr := temporary.Write(body)
	if err := errors.Join(writeErr, temporary.Close()); err != nil {
		_ = os.Remove(temporary.Name())
		return err
	}
	return os.Rename(temporary.Name(), filepath.Join(directory, tokenFile))
}

// readToken waits for what podTokens wrote and removes it from the exchange
// volume, which outlives the steps.
func readToken(ctx context.Context, exchange string) (string, error) {
	path := filepath.Join(exchange, tokenFile)
	if err := waitFile(ctx, path); err != nil {
		return "", err
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(body), os.Remove(path)
}

func waitFile(ctx context.Context, path string) error {
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// Prepare runs in the init container, which holds no credentials. It proves the
// network is locked down before the agent container receives the Secret and
// the run's GitHub token.
func Prepare(ctx context.Context, exchange, source string) error {
	if err := waitFile(ctx, filepath.Join(exchange, "ready")); err != nil {
		return err
	}
	if err := ProbeNetwork(ctx); err != nil {
		return err
	}
	return os.MkdirAll(source, 0o700)
}

// useProxy has what this container runs, a run's steps or a build's clone and
// setup, use the egress proxy at address and trust its certificate. The proxy
// signs for every host a credential is bound to, whoever asks.
func useProxy(ctx context.Context, address string) error {
	access, err := egress.SharedAccess(ctx, address)
	if err != nil {
		return err
	}
	access.Direct = "localhost,127.0.0.1,::1"
	encoded, err := json.Marshal(access)
	if err != nil {
		return err
	}
	return os.Setenv(runner.AccessEnv, string(encoded))
}

// Inside runs in the agent container, whose steps reach HTTPS hosts through
// proxy. It writes the result and then stays alive until the connector has read it and deletes the Job.
func Inside(ctx context.Context, proxy, exchange, root, home string) error {
	request, err := readPodRequest(exchange)
	if err != nil {
		return err
	}
	tokens, err := readToken(ctx, exchange)
	if err != nil {
		return err
	}
	if request.RunRequest, err = withPodTokens(request.RunRequest, tokens); err != nil {
		return err
	}
	opening, outcome := howStarted(exchange, request)
	if err = os.Setenv(runner.WarmEnv, opening); err != nil {
		return err
	}
	result := runner.RunResult{State: runner.StateFailed}
	if err := useProxy(ctx, proxy); err != nil {
		result.Error = err.Error()
	} else {
		result = runner.RunInside(ctx, request.RunRequest, root, home, filepath.Join(exchange, "runtime"))
	}
	result.Warm = outcome
	if err = runner.WriteResult(filepath.Join(exchange, "result.json"), result); err != nil {
		return err
	}
	return stayDone(ctx, exchange)
}

// stayDone says the container's work is done, and keeps it alive until the
// connector deletes the Job.
func stayDone(ctx context.Context, exchange string) error {
	if err := os.WriteFile(filepath.Join(exchange, "done"), []byte("done"), 0o600); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}
