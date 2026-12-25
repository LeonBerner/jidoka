package runner

import (
	"context"
	"errors"
	"fmt"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/githubapp"
)

type RunResult struct {
	State       State
	Report      *runnerv1.Report
	Error       string
	Stages      []runnerv1.StageResult
	Patch       []byte                    `json:",omitempty"`
	Ship        *runnerv1.Ship            `json:",omitempty"`
	FailedStep  string                    `json:"failed_step,omitempty"`
	GateStep    string                    `json:"gate_step,omitempty"`
	GateDetails string                    `json:"gate_details,omitempty"`
	Checkpoint  *runnerv1.Checkpoint      `json:"checkpoint,omitempty"`
	Triggers    []runnerv1.TriggerRequest `json:"triggers,omitempty"`
	Change      *runnerv1.Change          `json:"change,omitempty"`
	Route       *runnerv1.Route           `json:"route,omitempty"`
	CheckCause  *runnerv1.CheckCause      `json:"check_cause,omitempty"`
	Reviews     []runnerv1.Review         `json:"reviews,omitempty"`
	Holdout     *runnerv1.Holdout         `json:"holdout,omitempty"`
	PushHeld    *runnerv1.PushHeld        `json:"push_held,omitempty"`
	UsageLimit  *runnerv1.UsageLimit      `json:"usage_limit,omitempty"`
	Warm        runnerv1.WarmOutcome      `json:"warm,omitempty"`
	OverBudget  *runnerv1.OverBudget      `json:"over_budget,omitempty"`
}

func ForgeEndpoint(request runnerv1.RunRequest, repo forge.RepoRef) forge.Endpoint {
	kind := request.ForgeKind
	if kind == "" {
		kind = forge.HostKind(repo.Host)
	}
	return forge.Endpoint{Kind: kind, APIURL: request.ForgeAPIURL}
}

func readEndpoint(read runnerv1.ReadRepository, repo forge.RepoRef) forge.Endpoint {
	kind := read.ForgeKind
	if kind == "" {
		kind = forge.HostKind(repo.Host)
	}
	return forge.Endpoint{Kind: kind, APIURL: read.ForgeAPIURL}
}

func ExpiringToken(request runnerv1.RunRequest) bool {
	if request.ForgeToken == "" {
		return false
	}
	repo, err := forge.ParseRepo(request.Repository)
	return err != nil || ForgeEndpoint(request, repo).Kind == forge.KindGitHub
}

// A container or sandbox cannot ask the control plane for a new token between
// steps. So the token it starts with must last the whole run.
func CheckTokenLasts(request runnerv1.RunRequest, timeout time.Duration, run string) error {
	if ExpiringToken(request) && timeout > githubapp.TokenLifetime {
		return fmt.Errorf("the run timeout of %s is longer than the one GitHub App token %s keeps, which lasts %s; set the pipeline's timeout or run_timeout to %s or less", timeout, run, githubapp.TokenLifetime, githubapp.TokenLifetime)
	}
	return nil
}

// Ended is a run that stopped at err, before its steps could say how it ended.
func Ended(ctx context.Context, err error) RunResult {
	return RunResult{State: endedState(ctx), Error: err.Error()}
}

func endedState(ctx context.Context) State {
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return StateCancelled
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return StateTimedOut
	}
	return StateFailed
}

var ErrNoForgeToken = errors.New("no forge token: give the control plane a GitHub App (github.app), or set GH_TOKEN on the runner")

type Tokens struct {
	Forge string
	Agent string
	Read  []string
}

// A GitHub repository the run may read that came without a token is read with
// GH_TOKEN, which goes to no other forge.
func RunTokens(request runnerv1.RunRequest, getenv func(string) string) (Tokens, error) {
	fallback := getenv(config.GitHubTokenEnv)
	token, err := RunToken(request, fallback)
	if err != nil {
		return Tokens{}, err
	}
	tokens := Tokens{Forge: token, Agent: request.AgentToken, Read: make([]string, len(request.Read))}
	if request.ForgeToken == "" && tokens.Agent == "" {
		tokens.Agent = getenv(config.ReadTokenEnv)
	}
	for index, each := range request.Read {
		if _, err := forge.ParseRepo(each.Repository); err != nil {
			return Tokens{}, err
		}
		tokens.Read[index] = each.Token
		if tokens.Read[index] == "" && ReadsWithFallback(each) {
			tokens.Read[index] = fallback
		}
		if tokens.Read[index] == "" {
			return Tokens{}, fmt.Errorf("no token to read %s: %w", each.Repository, ErrNoForgeToken)
		}
	}
	return tokens, nil
}

func RunToken(request runnerv1.RunRequest, fallback string) (string, error) {
	if request.ForgeToken != "" {
		return request.ForgeToken, nil
	}
	if fallback != "" {
		return fallback, nil
	}
	return "", ErrNoForgeToken
}
