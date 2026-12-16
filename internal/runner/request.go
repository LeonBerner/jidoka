package runner

import (
	"context"
	"errors"
	"fmt"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/githubapp"
)

// RunResult is what one run produced, on either runner type.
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
	Ship *runnerv1.Ship `json:",omitempty"`
	// FailedStep names the step that failed or timed out, when any.
	FailedStep string `json:"failed_step,omitempty"`
	// GateStep names the gate step that paused the run, when State is StateWaiting.
	GateStep string `json:"gate_step,omitempty"`
	// GateDetails holds the optional details file body read at a gate step.
	GateDetails string `json:"gate_details,omitempty"`
	// Checkpoint holds workspace commits, uncommitted changes and control files
	// captured when a step after checkout fails or pauses at a gate.
	Checkpoint *runnerv1.Checkpoint `json:"checkpoint,omitempty"`
	// Triggers lists downstream pipelines recorded by trigger steps during the run.
	Triggers []runnerv1.TriggerRequest `json:"triggers,omitempty"`
	// Change is what the job's branch holds beyond the commit it started
	// from, or nil when the workspace has no git repository.
	Change *runnerv1.Change `json:"change,omitempty"`
	// LessonGroups is what the run left in runnerv1.LessonGroupsFile, when
	// it succeeded.
	LessonGroups string `json:"lesson_groups,omitempty"`
	// Route is the route.json the run's agent left, or nil when it left none.
	Route *runnerv1.Route `json:"route,omitempty"`
	// Holdout is the holdout.json jidoka holdout left, or nil when it left
	// none or none that is valid.
	Holdout *runnerv1.Holdout `json:"holdout,omitempty"`
	// PushHeld is the push-held.json the failed step left, or nil when it left
	// none or none that is valid.
	PushHeld *runnerv1.PushHeld `json:"push_held,omitempty"`
	// Warm is how a run whose request had Warm started.
	Warm runnerv1.WarmOutcome `json:"warm,omitempty"`
}

// ForgeEndpoint is how the run's steps reach repo, the request's Repository.
func ForgeEndpoint(request runnerv1.RunRequest, repo forge.RepoRef) forge.Endpoint {
	kind := request.ForgeKind
	if kind == "" {
		kind = forge.HostKind(repo.Host)
	}
	return forge.Endpoint{Kind: kind, APIURL: request.ForgeAPIURL}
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

// ErrNoForgeToken means a run has no token of its own and the runner has no
// GH_TOKEN to fall back on.
var ErrNoForgeToken = errors.New("no forge token: give the control plane a GitHub App (github.app), or set GH_TOKEN on the runner")

// RunToken is the token a run's steps use: the run's own, or else fallback,
// the runner's GH_TOKEN.
func RunToken(request runnerv1.RunRequest, fallback string) (string, error) {
	if request.ForgeToken != "" {
		return request.ForgeToken, nil
	}
	if fallback != "" {
		return fallback, nil
	}
	return "", ErrNoForgeToken
}
