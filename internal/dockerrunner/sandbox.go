// Package dockerrunner runs the steps of one job per ephemeral Docker container.
package dockerrunner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/LeonBerner/jidoka/internal/runner"
)

const (
	// ExchangeDirectory holds request.json, result.json and runtime/runs/<id>/events.jsonl.
	ExchangeDirectory = "/exchange"
	// WorkDirectory holds the isolated per-run workspace and control mounts.
	WorkDirectory = "/work"
	// HomeDirectory is the isolated per-run home directory inside the container.
	HomeDirectory = "/home/agent"
)

// Sandbox executes one run inside an ephemeral Docker container. It reads
// request.json from exchange, runs all steps in root with isolated home, writes
// result.json atomically, and returns so the container exits cleanly.
func Sandbox(ctx context.Context, exchange, root, home string) error {
	request, err := runner.ReadRequest(filepath.Join(exchange, "request.json"))
	if err != nil {
		return err
	}
	body, err := json.Marshal(runner.RunInside(ctx, request, root, home, filepath.Join(exchange, "runtime")))
	if err != nil {
		return fmt.Errorf("encode sandbox result: %w", err)
	}
	return writeResultAtomic(filepath.Join(exchange, "result.json"), body)
}

func writeResultAtomic(path string, body []byte) error {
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
