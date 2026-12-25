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

type podRequest struct {
	runnerv1.RunRequest
	Access      egress.Access    `json:"access"`
	Environment []string         `json:"environment,omitempty"`
	ResultKey   runner.ResultKey `json:"result_key"`
}

func readPodRequest(exchange string) (podRequest, error) {
	var request podRequest
	body, err := os.ReadFile(filepath.Join(exchange, "request.json"))
	if err == nil {
		err = json.Unmarshal(body, &request)
	}
	if err != nil {
		return request, fmt.Errorf("read sandbox request: %w", err)
	}
	return request, nil
}

// takePodRequest removes the request once it reads it, so no step finds the
// result key in it.
func takePodRequest(exchange string) (podRequest, error) {
	request, err := readPodRequest(exchange)
	if err != nil {
		return request, err
	}
	return request, os.Remove(filepath.Join(exchange, "request.json"))
}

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

func Prepare(ctx context.Context, exchange, source string) error {
	if err := waitFile(ctx, filepath.Join(exchange, "ready")); err != nil {
		return err
	}
	request, err := readPodRequest(exchange)
	if err != nil {
		return err
	}
	if err := ProbeNetwork(ctx, request.Access.Proxy); err != nil {
		return err
	}
	return os.MkdirAll(source, 0o700)
}

func useProxy(access egress.Access) error {
	encoded, err := json.Marshal(access)
	if err != nil {
		return err
	}
	return os.Setenv(runner.AccessEnv, string(encoded))
}

func Inside(ctx context.Context, exchange, root, home string) error {
	request, err := takePodRequest(exchange)
	if err != nil {
		return err
	}
	for _, entry := range request.Environment {
		name, placeholder, _ := strings.Cut(entry, "=")
		if err := os.Setenv(name, placeholder); err != nil {
			return err
		}
	}
	result := runnerv1.Completion{State: runner.StateFailed}
	if err := useProxy(request.Access); err != nil {
		result.Error = err.Error()
	} else {
		result = runner.RunInside(ctx, request.RunRequest, root, home, filepath.Join(exchange, "runtime"))
	}
	if err = runner.WriteResult(filepath.Join(exchange, "result.json"), request.ResultKey, result); err != nil {
		return err
	}
	return stayDone(ctx, exchange)
}

func stayDone(ctx context.Context, exchange string) error {
	if err := os.WriteFile(filepath.Join(exchange, "done"), []byte("done"), 0o600); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}
