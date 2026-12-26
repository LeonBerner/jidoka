package contract

import (
	"encoding/json"
	"fmt"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
)

const (
	// VariablePrefix starts the variable of each of a run's vars, and
	// InputPrefix that of each input. The name follows in upper case.
	VariablePrefix = "TSUNE_"
	InputPrefix    = "TSUNE_INPUT_"
)

// The variables that say what the run is. internal/forgeauth has those that
// hold a credential.
const (
	// DirectoryEnv names the control directory.
	DirectoryEnv = "TSUNE_DIR"
	RunIDEnv     = "TSUNE_RUN_ID"
	JobIDEnv     = "TSUNE_JOB_ID"
	PipelineEnv  = "TSUNE_PIPELINE"
	RepoEnv      = "TSUNE_REPO"
	BranchEnv    = "TSUNE_BRANCH"
	// BaseBranchEnv is empty for the repository's default branch.
	BaseBranchEnv = "TSUNE_BASE_BRANCH"
	// BaseRefEnv is what the steps branch from and diff against.
	BaseRefEnv  = "TSUNE_BASE_REF"
	BaseSHAEnv  = "TSUNE_BASE_SHA"
	StartSHAEnv = "TSUNE_START_SHA"
	HeadSHAEnv  = "TSUNE_HEAD_SHA"
	MergeSHAEnv = "TSUNE_MERGE_SHA"
	// PullRequestEnv holds the number of the pull request that the job
	// recorded. A run of a job with none does not have it.
	PullRequestEnv  = "TSUNE_PR"
	ReplayPREnv     = "TSUNE_REPLAY_PR"
	IssueEnv        = "TSUNE_ISSUE"
	PartOfEnv       = "TSUNE_PART_OF"
	JobURLEnv       = "TSUNE_JOB_URL"
	ParentJobIDEnv  = "TSUNE_PARENT_JOB_ID"
	ParentJobURLEnv = "TSUNE_PARENT_JOB_URL"

	StartedByEnv      = "TSUNE_STARTED_BY"
	StartedByEmailEnv = "TSUNE_STARTED_BY_EMAIL"
	StartedFromEnv    = "TSUNE_STARTED_FROM"

	// FailedCheckEnv names the failed check PR Steward sent the run to fix. A
	// run with none does not have it.
	FailedCheckEnv = "TSUNE_FAILED_CHECK"
	AutoMergeEnv   = "TSUNE_AUTO_MERGE"
)

const (
	// BudgetEnv tells a step what it may still spend, as a runnerv1.Budget in
	// JSON. tsune agent stops an agent that passes it. It is unset when nothing
	// caps the step.
	BudgetEnv = "TSUNE_BUDGET"
	// PricesEnv holds the run's prices, as a JSON list of runnerv1.Price. With
	// it, tsune agent can price what an agent spent when its harness reports no
	// cost.
	PricesEnv = "TSUNE_PRICES"
)

// The variables that tell a step of the project's home repository: its name,
// where its clone is and the commit the clone is at. A run without one has none
// of them.
const (
	HomeRepoEnv       = "TSUNE_HOME_REPO"
	HomeRepoDirEnv    = "TSUNE_HOME_REPO_DIR"
	HomeRepoCommitEnv = "TSUNE_HOME_REPO_SHA"
)

// The variables that tell a step in a home repository of its projects. Each is
// a list of repository names with a space between them. ReadReposEnv lists
// those the run may read, which tsune checkout --read clones.
// UnreadableReposEnv lists those left out of them. A run with none has
// neither.
const (
	ReadReposEnv       = "TSUNE_READ_REPOS"
	UnreadableReposEnv = "TSUNE_UNREADABLE_REPOS"
)

// SiblingsEnv tells a step of the run's siblings, as a JSON list of
// runnerv1.Sibling. A run with none gets an empty value.
const SiblingsEnv = "TSUNE_SIBLINGS"

// The variables tsune push reads besides the job's own.
const (
	// PushGuardEnv holds the run's runnerv1.PushGuard as JSON. It is in the
	// environment, not in the control directory, which a step can rewrite for
	// the steps after it.
	PushGuardEnv = "TSUNE_PUSH_GUARD"
	// PushAllowedByEnv names who let a held push through. Only the step that
	// held gets it, in the run that carries on from that step.
	PushAllowedByEnv = "TSUNE_PUSH_ALLOWED_BY"
	// SecretNamesEnv names, separated by commas, the variables of the step that
	// hold the runner's secrets, besides the forge token. It never holds a value.
	SecretNamesEnv = "TSUNE_SECRET_NAMES"
)

const (
	// HandoffFDEnv names the file descriptor on which tsune merge hands the pull
	// request to the runner, as a JSON runnerv1.Ship. The runner opens it only for
	// a merge step. So no other step can hand a pull request over, and nothing
	// that an earlier step left running can either.
	HandoffFDEnv = "TSUNE_HANDOFF_FD"
	// HoldoutFilesEnv holds the held-out files for the command of tsune
	// holdout, one to a line.
	HoldoutFilesEnv = "TSUNE_HOLDOUT_FILES"
	// ProcessOwnerEnv is the mark by which a runner finds what its steps left
	// running.
	ProcessOwnerEnv = "TSUNE_PROCESS_OWNER"
)

// ProxySecretEnv belongs to the control plane, and no step may hold it: whoever sends its value can
// sign in as any member.
const ProxySecretEnv = "TSUNE_PROXY_SECRET"

// ParseBudget reads the budget BudgetEnv carries. Empty is no budget.
func ParseBudget(value string) (*runnerv1.Budget, error) {
	if value == "" {
		return nil, nil
	}
	var budget runnerv1.Budget
	if err := json.Unmarshal([]byte(value), &budget); err != nil {
		return nil, fmt.Errorf("%s: %w", BudgetEnv, err)
	}
	if err := budget.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", BudgetEnv, err)
	}
	if budget.IsZero() {
		return nil, nil
	}
	return &budget, nil
}

// ParsePrices reads the prices PricesEnv carries. Empty is no prices.
func ParsePrices(value string) ([]runnerv1.Price, error) {
	if value == "" {
		return nil, nil
	}
	var prices []runnerv1.Price
	if err := json.Unmarshal([]byte(value), &prices); err != nil {
		return nil, fmt.Errorf("%s: %w", PricesEnv, err)
	}
	if err := runnerv1.ValidatePrices(prices); err != nil {
		return nil, fmt.Errorf("%s: %w", PricesEnv, err)
	}
	return prices, nil
}
