// Package dockerrunner runs the steps of one job per ephemeral Docker container.
package dockerrunner

import (
	"context"
	"path/filepath"

	"github.com/LeonBerner/jidoka/internal/runner"
)

const (
	ExchangeDirectory = "/exchange"
	WorkDirectory     = "/work"
	HomeDirectory     = "/home/agent"
	resultKeyFile     = "result-key"
)

func Inside(ctx context.Context, exchange, root, home string) error {
	key, err := runner.TakeResultKey(filepath.Join(exchange, resultKeyFile))
	if err != nil {
		return err
	}
	request, err := runner.ReadRequest(filepath.Join(exchange, "request.json"))
	if err != nil {
		return err
	}
	return runner.WriteResult(filepath.Join(exchange, "result.json"), key, runner.RunInside(ctx, request, root, home, filepath.Join(exchange, "runtime")))
}
