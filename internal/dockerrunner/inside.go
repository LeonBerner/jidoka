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
	HomeDirectory = "/home/agent"
)

// Inside reads request.json from exchange and writes result.json there
// atomically.
func Inside(ctx context.Context, exchange, root, home string) error {
	request, err := runner.ReadRequest(filepath.Join(exchange, "request.json"))
	if err != nil {
		return err
	}
	return runner.WriteResult(filepath.Join(exchange, "result.json"), runner.RunInside(ctx, request, root, home, filepath.Join(exchange, "runtime")))
}
