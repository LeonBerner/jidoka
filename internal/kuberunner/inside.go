// Package kuberunner runs the steps of one job per Kubernetes Job.
package kuberunner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/egress"
	"github.com/LeonBerner/jidoka/internal/runner"
)

const MaxLog = 10 << 20

// SourceDirectory holds the workspace. The emptyDir mount above it is
// root-owned, so the non-root init container creates this child.
const SourceDirectory = "/source/repository"

const HomeDirectory = "/home/agent"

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

const accessFile = "access"

// ReceiveAccess writes a new file and renames it, so a retried send replaces the first.
func ReceiveAccess(input io.Reader, directory string) error {
	body, err := io.ReadAll(io.LimitReader(input, maxAccess+1))
	if err != nil {
		return err
	}
	if len(body) > maxAccess || !json.Valid(body) {
		return errors.New("invalid sandbox access")
	}
	temporary, err := os.CreateTemp(directory, ".access-*")
	if err != nil {
		return err
	}
	_, writeErr := temporary.Write(body)
	if err := errors.Join(writeErr, temporary.Close()); err != nil {
		_ = os.Remove(temporary.Name())
		return err
	}
	return os.Rename(temporary.Name(), filepath.Join(directory, accessFile))
}

const maxAccess = 128 << 10

// readAccess removes the access from the exchange volume, which outlives the clone.
func readAccess(ctx context.Context, exchange string) (egress.Access, error) {
	var access egress.Access
	path := filepath.Join(exchange, accessFile)
	if err := waitFile(ctx, path); err != nil {
		return access, err
	}
	body, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(body, &access)
	}
	return access, errors.Join(err, os.Remove(path))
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

func proxyPassword(access egress.Access) string {
	proxy, err := url.Parse(access.Proxy)
	if err != nil || proxy.User == nil {
		return ""
	}
	password, _ := proxy.User.Password()
	return password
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
	opening, outcome := howStarted(exchange, request)
	if err = os.Setenv(runner.WarmEnv, opening); err != nil {
		return err
	}
	for _, entry := range request.Environment {
		name, placeholder, _ := strings.Cut(entry, "=")
		if err := os.Setenv(name, placeholder); err != nil {
			return err
		}
	}
	result := runner.RunResult{State: runner.StateFailed}
	if err := useProxy(request.Access); err != nil {
		result.Error = err.Error()
	} else {
		result = runner.RunInside(ctx, request.RunRequest, root, home, filepath.Join(exchange, "runtime"))
	}
	result.Warm = outcome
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
