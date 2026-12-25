package agentrunner

import (
	"context"
	"errors"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/kuberunner"
)

// Credentials live in one Secret that the cluster's egress proxy and the Jobs
// read, so this process never holds them.
type Kubernetes struct {
	connector     kuberunner.Connector
	dataDirectory string
}

func NewKubernetes(runnerConfig Settings) (*Kubernetes, error) {
	if runnerConfig.Kubernetes == nil {
		return nil, errors.New("this runner has no [kubernetes] configuration")
	}
	runnerConfig, err := runnerConfig.completeSteps("")
	if err != nil {
		return nil, err
	}
	if err := runnerConfig.Kubernetes.Validate(); err != nil {
		return nil, err
	}
	connector := kuberunner.Connector{Config: *runnerConfig.Kubernetes, Env: runnerConfig.Env, Credentials: runnerConfig.Credentials}
	return &Kubernetes{connector: connector, dataDirectory: runnerConfig.DataDirectory}, nil
}

func (k *Kubernetes) Execute(ctx context.Context, request runnerv1.RunRequest) runnerv1.Completion {
	return k.connector.Execute(ctx, request, k.dataDirectory)
}
