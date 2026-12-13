package agentrunner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/dockerrunner"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// Docker runs each job in its own hardened, ephemeral Docker container.
type Docker struct {
	connector     dockerrunner.Connector
	dataDirectory string
}

// NewDocker validates the Docker configuration, verifies every configured env
// variable is present on the host, and checks that Docker (and any configured
// runtime such as runsc) is available.
func NewDocker(ctx context.Context, runnerConfig config.Runner, log io.Writer) (*Docker, error) {
	if runnerConfig.Docker == nil {
		return nil, errors.New("this runner has no docker configuration")
	}
	cfg := runnerConfig.Docker.WithDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	effectiveEnv := runnerConfig.EffectiveEnv()
	for _, name := range effectiveEnv {
		if os.Getenv(name) == "" {
			return nil, fmt.Errorf("env: %s is not set", name)
		}
	}
	connector := dockerrunner.Connector{
		Config:   cfg,
		Env:      effectiveEnv,
		RunnerID: dockerrunner.RunnerID(runnerConfig.DataDirectory),
		ACP:      runnerConfig.ACP,
	}
	if err := connector.CheckRuntime(ctx, log); err != nil {
		return nil, err
	}
	if runnerConfig.WarmWorkspaces {
		// A warm workspace is only as good as the image it was built in, so
		// each image, by name and by ID, keeps its own.
		scope := strings.TrimSuffix("docker "+cfg.Image+" "+connector.ImageID(ctx), " ")
		warm, err := runner.OpenWarmStore(runnerConfig.DataDirectory, scope, environmentOf(os.Getenv, environmentAllowlist))
		if err != nil {
			return nil, err
		}
		connector.Warm, connector.RefreshToken = warm, refreshToken(runnerConfig)
	}
	return &Docker{
		connector:     connector,
		dataDirectory: runnerConfig.DataDirectory,
	}, nil
}

func (d *Docker) Execute(ctx context.Context, request runnerv1.RunRequest) runner.RunResult {
	return d.connector.Execute(ctx, request, d.dataDirectory)
}

// WarmStore is where the runner keeps its warm workspaces, or nil when it
// keeps none.
func (d *Docker) WarmStore() *runner.WarmStore { return d.connector.Warm }

func (d *Docker) ProbeHarnesses(ctx context.Context) ([]string, error) {
	return d.connector.ProbeHarnesses(ctx)
}

// SweepOrphans removes Docker containers left behind by a prior crashed daemon
// sharing this runner's data directory.
func (d *Docker) SweepOrphans(ctx context.Context, log io.Writer) error {
	_, err := d.connector.SweepOrphans(ctx, log)
	return err
}
