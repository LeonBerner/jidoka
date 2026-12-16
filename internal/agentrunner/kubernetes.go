package agentrunner

import (
	"context"
	"errors"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/kuberunner"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// Kubernetes runs each agent in its own gVisor Job. Credentials live in one
// Secret that the cluster's egress proxy and the Jobs read, so this process
// never holds them.
type Kubernetes struct {
	connector     kuberunner.Connector
	dataDirectory string
}

func NewKubernetes(runnerConfig config.Runner) (*Kubernetes, error) {
	if runnerConfig.Kubernetes == nil {
		return nil, errors.New("this runner has no [kubernetes] configuration")
	}
	if err := runnerConfig.Kubernetes.Validate(); err != nil {
		return nil, err
	}
	connector := kuberunner.Connector{Config: *runnerConfig.Kubernetes, Env: runnerConfig.Env, Credentials: runnerConfig.Credentials}
	if runnerConfig.WarmWorkspaces {
		connector.Warm, connector.RefreshToken = &kuberunner.WarmImages{Repository: runnerConfig.Kubernetes.WarmRepository}, refreshToken(runnerConfig)
	}
	return &Kubernetes{connector: connector, dataDirectory: runnerConfig.DataDirectory}, nil
}

// KeepsWarmWorkspaces reports whether the runner starts runs from warm
// workspaces.
func (k *Kubernetes) KeepsWarmWorkspaces() bool { return k.connector.Warm != nil }

func (k *Kubernetes) Execute(ctx context.Context, request runnerv1.RunRequest) runner.RunResult {
	return k.connector.Execute(ctx, request, k.dataDirectory)
}
