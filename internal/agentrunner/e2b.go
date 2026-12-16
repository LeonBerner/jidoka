package agentrunner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/e2brunner"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// E2B runs each run in its own E2B sandbox. The API key stays with this
// process, and a run's token and env values reach only its own sandbox. Its
// template decides the harnesses, so it takes any run, as Kubernetes does.
type E2B struct {
	connector     e2brunner.Connector
	dataDirectory string
}

// NewE2B validates the e2b configuration and checks that the API key and
// every variable in env are set.
func NewE2B(runnerConfig config.Runner) (*E2B, error) {
	if runnerConfig.E2B == nil {
		return nil, errors.New("this runner has no e2b configuration")
	}
	cfg := runnerConfig.E2B.WithDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	key := os.Getenv(config.E2BAPIKeyEnv)
	if key == "" {
		return nil, fmt.Errorf("%s is not set", config.E2BAPIKeyEnv)
	}
	for _, name := range runnerConfig.Env {
		if os.Getenv(name) == "" {
			return nil, fmt.Errorf("env: %s is not set", name)
		}
	}
	connector := e2brunner.Connector{
		Config:   cfg,
		Env:      runnerConfig.Env,
		APIKey:   key,
		RunnerID: e2brunner.RunnerID(runnerConfig.DataDirectory),
	}
	if runnerConfig.WarmWorkspaces {
		warm, err := e2brunner.OpenWarmSnapshots(runnerConfig.DataDirectory, cfg.Template)
		if err != nil {
			return nil, err
		}
		connector.Warm, connector.RefreshToken = warm, refreshToken(runnerConfig)
	}
	return &E2B{connector: connector, dataDirectory: runnerConfig.DataDirectory}, nil
}

// KeepsWarmWorkspaces reports whether the runner starts runs from warm
// workspaces.
func (e *E2B) KeepsWarmWorkspaces() bool { return e.connector.Warm != nil }

func (e *E2B) Execute(ctx context.Context, request runnerv1.RunRequest) runner.RunResult {
	return e.connector.Execute(ctx, request, e.dataDirectory)
}

// SweepOrphans kills the sandboxes a crashed daemon with this runner's data
// directory on this host left running, and deletes the snapshots it no longer
// needs.
func (e *E2B) SweepOrphans(ctx context.Context, log io.Writer) error {
	_, err := e.connector.SweepOrphans(ctx, log)
	return err
}
