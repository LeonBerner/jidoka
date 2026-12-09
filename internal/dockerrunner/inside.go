// Package dockerrunner runs the steps of one job per ephemeral Docker container.
package dockerrunner

import (
	"context"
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

// Inside executes one run inside an ephemeral Docker container. It reads
// request.json from exchange, runs all steps in root with isolated home, writes
// result.json atomically, and returns so the container exits cleanly.
func Inside(ctx context.Context, exchange, root, home string) error {
	request, err := runner.ReadRequest(filepath.Join(exchange, "request.json"))
	if err != nil {
		return err
	}
	return runner.WriteResult(filepath.Join(exchange, "result.json"), runner.RunInside(ctx, request, root, home, filepath.Join(exchange, "runtime")))
}
