package contract

import (
	"encoding/json"
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

const (
	// VariablePrefix starts the variable of each of a run's vars, and
	// InputPrefix that of each input. The name follows in upper case.
	VariablePrefix = "JIDOKA_"
	InputPrefix    = "JIDOKA_INPUT_"
)

// The variables that say what the run is. internal/forgeauth has those that
// hold a credential.
const (
	// DirectoryEnv names the control directory.
	DirectoryEnv = "JIDOKA_DIR"
	RunIDEnv     = "JIDOKA_RUN_ID"
	JobIDEnv     = "JIDOKA_JOB_ID"
	PipelineEnv  = "JIDOKA_PIPELINE"
	RepoEnv      = "JIDOKA_REPO"
	BranchEnv    = "JIDOKA_BRANCH"
	// BaseBranchEnv is empty for the repository's default branch.
	BaseBranchEnv = "JIDOKA_BASE_BRANCH"
	// BaseRefEnv is what the steps branch from and diff against.
	BaseRefEnv  = "JIDOKA_BASE_REF"
	BaseSHAEnv  = "JIDOKA_BASE_SHA"
	StartSHAEnv = "JIDOKA_START_SHA"
	HeadSHAEnv  = "JIDOKA_HEAD_SHA"
	MergeSHAEnv = "JIDOKA_MERGE_SHA"
	// PullRequestEnv holds the number of the pull request that the job
	// recorded. A run of a job with none does not have it.
	PullRequestEnv  = "JIDOKA_PR"
	ReplayPREnv     = "JIDOKA_REPLAY_PR"
	IssueEnv        = "JIDOKA_ISSUE"
	PartOfEnv       = "JIDOKA_PART_OF"
	JobURLEnv       = "JIDOKA_JOB_URL"
	ParentJobIDEnv  = "JIDOKA_PARENT_JOB_ID"
	ParentJobURLEnv = "JIDOKA_PARENT_JOB_URL"

	StartedByEnv      = "JIDOKA_STARTED_BY"
	StartedByEmailEnv = "JIDOKA_STARTED_BY_EMAIL"
	StartedFromEnv    = "JIDOKA_STARTED_FROM"

	// FailedCheckEnv names the failed check PR Steward sent the run to fix. A
	// run with none does not have it.
	FailedCheckEnv = "JIDOKA_FAILED_CHECK"
	AutoMergeEnv   = "JIDOKA_AUTO_MERGE"
)

// The settings of the step that replace those in an agent's file.
const (
	HarnessEnv = "JIDOKA_HARNESS"
	ModelEnv   = "JIDOKA_MODEL"
	EffortEnv  = "JIDOKA_EFFORT"
	AdvisorEnv = "JIDOKA_ADVISOR"
)

const (
	// BudgetEnv tells a step what it may still spend, as a runnerv1.Budget in
	// JSON. jidoka agent stops an agent that passes it. It is unset when nothing
	// caps the step.
	BudgetEnv = "JIDOKA_BUDGET"
	// PricesEnv holds the run's prices, as a JSON list of runnerv1.Price. With
	// it, jidoka agent can price what an agent spent when its harness reports no
	// cost.
	PricesEnv = "JIDOKA_PRICES"
)

// The variables that tell a step of the project's home repository: its name,
// where its clone is and the commit the clone is at. A run without one has none
// of them.
const (
	HomeRepoEnv       = "JIDOKA_HOME_REPO"
	HomeRepoDirEnv    = "JIDOKA_HOME_REPO_DIR"
	HomeRepoCommitEnv = "JIDOKA_HOME_REPO_SHA"
)

// The variables that tell a step in a home repository of its projects. Each is
// a list of repository names with a space between them. ReadReposEnv lists
// those the run may read, which jidoka checkout --read clones.
// UnreadableReposEnv lists those left out of them. A run with none has
// neither.
const (
	ReadReposEnv       = "JIDOKA_READ_REPOS"
	UnreadableReposEnv = "JIDOKA_UNREADABLE_REPOS"
)

// SiblingsEnv tells a step of the run's siblings, as a JSON list of
// runnerv1.Sibling. A run with none gets an empty value.
const SiblingsEnv = "JIDOKA_SIBLINGS"

// The variables jidoka push reads besides the job's own.
const (
	// PushGuardEnv holds the run's runnerv1.PushGuard as JSON. It is in the
	// environment, not in the control directory, which a step can rewrite for
	// the steps after it.
	PushGuardEnv = "JIDOKA_PUSH_GUARD"
	// PushAllowedByEnv names who let a held push through. Only the step that
	// held gets it, in the run that carries on from that step.
	PushAllowedByEnv = "JIDOKA_PUSH_ALLOWED_BY"
	// SecretNamesEnv names, separated by commas, the variables of the step that
	// hold the runner's secrets, besides the forge token. It never holds a value.
	SecretNamesEnv = "JIDOKA_SECRET_NAMES"
)

const (
	// HandoffFDEnv names the file descriptor on which jidoka merge hands the pull
	// request to the runner, as a JSON runnerv1.Ship. The runner opens it only for
	// a merge step. So no other step can hand a pull request over, and nothing
	// that an earlier step left running can either.
	HandoffFDEnv = "JIDOKA_HANDOFF_FD"
	// HoldoutFilesEnv holds the held-out files for the command of jidoka
	// holdout, one to a line.
	HoldoutFilesEnv = "JIDOKA_HOLDOUT_FILES"
	// ProcessOwnerEnv is the mark by which a runner finds what its steps left
	// running.
	ProcessOwnerEnv = "JIDOKA_PROCESS_OWNER"
)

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
