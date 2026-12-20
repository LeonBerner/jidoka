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
	State  State
	Report *runnerv1.Report
	Error  string
	Stages []runnerv1.StageResult
	// Patch is the change a step saved in runnerv1.PatchFile, because it
	// could not push it.
	Patch []byte `json:",omitempty"`
	// Ship is what the merge step handed over on runnerv1.HandoffFDEnv, for
	// the control plane to see the pull request through its checks.
	Ship        *runnerv1.Ship `json:",omitempty"`
	FailedStep  string         `json:"failed_step,omitempty"`
	GateStep    string         `json:"gate_step,omitempty"`
	GateDetails string         `json:"gate_details,omitempty"`
	// Checkpoint holds workspace commits, uncommitted changes and control files
	// captured when a step after checkout fails or pauses at a gate.
	Checkpoint *runnerv1.Checkpoint      `json:"checkpoint,omitempty"`
	Triggers   []runnerv1.TriggerRequest `json:"triggers,omitempty"`
	// Change is what the job's branch holds beyond the commit it started
	// from, or nil when the workspace has no git repository.
	Change *runnerv1.Change `json:"change,omitempty"`
	// LessonGroups is what the run left in runnerv1.LessonGroupsFile, when
	// it succeeded.
	LessonGroups string `json:"lesson_groups,omitempty"`
	// Route is the route.json the run's agent left, or nil when it left none.
	Route *runnerv1.Route `json:"route,omitempty"`
	// CheckCause is the cause the run's agent gave for the failed check it
	// was sent to fix, when that ended the run.
	CheckCause *runnerv1.CheckCause `json:"check_cause,omitempty"`
	// Reviews are the reviews the run's steps left, oldest first.
	Reviews []runnerv1.Review `json:"reviews,omitempty"`
	// Holdout is the holdout.json jidoka holdout left, or nil when it left
	// none or none that is valid.
	Holdout *runnerv1.Holdout `json:"holdout,omitempty"`
	// PushHeld is the push-held.json the failed step left, or nil when it left
	// none or none that is valid.
	PushHeld *runnerv1.PushHeld `json:"push_held,omitempty"`
	// UsageLimit is the usage limit that stopped the failed step, or nil.
	UsageLimit *runnerv1.UsageLimit `json:"usage_limit,omitempty"`
	// Warm is how a run whose request had Warm started.
	Warm runnerv1.WarmOutcome `json:"warm,omitempty"`
	// OverBudget is the cap the failed step went past, or nil.
	OverBudget *runnerv1.OverBudget `json:"over_budget,omitempty"`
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

// ExpiringToken reports whether the run's token is a GitHub App token, which
// lasts githubapp.TokenLifetime. A Forgejo token does not expire.
func ExpiringToken(request runnerv1.RunRequest) bool {
	if request.ForgeToken == "" {
		return false
	}
	repo, err := forge.ParseRepo(request.Repository)
	return err != nil || ForgeEndpoint(request, repo).Kind == forge.KindGitHub
}

// CheckTokenLasts refuses a run whose GitHub App token would expire before its
// timeout. A container or sandbox cannot ask the control plane for a new token
// between steps, so the one it starts with must last the whole run. run names
// the kind of run, such as "a Docker run".
func CheckTokenLasts(request runnerv1.RunRequest, timeout time.Duration, run string) error {
	if ExpiringToken(request) && timeout > githubapp.TokenLifetime {
		return fmt.Errorf("the run timeout of %s is longer than the one GitHub App token %s keeps, which lasts %s; set the pipeline's timeout or run_timeout to %s or less", timeout, run, githubapp.TokenLifetime, githubapp.TokenLifetime)
	}
	return nil
}

// EndedState is the state of a run that stopped early: cancelled or timed out
// when ctx says so, and otherwise failed.
func EndedState(ctx context.Context) State {
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return StateCancelled
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return StateTimedOut
	}
	return StateFailed
}

var ErrNoForgeToken = errors.New("no forge token: give the control plane a GitHub App (github.app), or set GH_TOKEN on the runner")

// Tokens are what a run's steps reach its forges with.
type Tokens struct {
	// Forge is the token for the run's repository, as RunToken finds it.
	Forge string
	// Agent is the token the run's agents get for its repository, which only
	// reads, or empty when there is none and they keep Forge.
	Agent string
	// Read is the token for each repository in the request's Read, in its
	// order.
	Read []string
}

// RunTokens are a run's tokens. Without a token of the run's own, a runner
// uses its own GH_TOKEN from getenv, and gives its agents its own
// JIDOKA_READ_TOKEN, if it has one. A GitHub repository the run may read that
// came without a token is read with GH_TOKEN too, which goes to no other
// forge.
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
