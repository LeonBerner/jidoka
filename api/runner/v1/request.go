// Package runnerv1 is the runner protocol: every payload the control plane
// and its runners send each other, and the rules both sides apply to them. It
// imports nothing else from Jidoka, so the two sides share only this.
package runnerv1

import (
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Gate pauses a run between steps for human approval.
type Gate struct {
	Message       string `json:"message"`
	TimeoutMillis int64  `json:"timeout_millis,omitempty"`
	Details       string `json:"details,omitempty"`
}

// Trigger starts linked child jobs when this step runs: one of Pipeline, or
// one for each entry a step wrote to the control file From. Pipelines are the
// pipelines such an entry may ask for, the first its default, and Max the most
// entries the file may hold.
type Trigger struct {
	Pipeline  string            `json:"pipeline,omitempty"`
	Vars      map[string]string `json:"vars,omitempty"`
	From      string            `json:"from,omitempty"`
	Pipelines []string          `json:"pipelines,omitempty"`
	Max       int               `json:"max,omitempty"`
}

// Step is one shell command, approval gate, or downstream trigger of a pipeline.
// A command step runs with sh -c in the job's workspace. TimeoutMillis of zero
// means the rest of the run's time. IdleTimeoutMillis of zero means
// DefaultIdleTimeout.
type Step struct {
	Name              string   `json:"name"`
	Run               string   `json:"run,omitempty"`
	Gate              *Gate    `json:"gate,omitempty"`
	Trigger           *Trigger `json:"trigger,omitempty"`
	TimeoutMillis     int64    `json:"timeout_millis,omitempty"`
	IdleTimeoutMillis int64    `json:"idle_timeout_millis,omitempty"`
	Harness           string   `json:"harness,omitempty"`
	Model             string   `json:"model,omitempty"`
	// Effort is how hard the step's agents think, and Advisor the model they
	// may consult.
	Effort  string `json:"effort,omitempty"`
	Advisor string `json:"advisor,omitempty"`
	// Budget caps what the step may spend in one run. Nil sets no cap of its
	// own, and the run's budget still holds.
	Budget *Budget `json:"budget,omitempty"`
	// TraceParent is the W3C traceparent of the step's span in its job's
	// trace, or empty when the job is not traced. The runner gives it to the
	// step as TRACEPARENT, so a tool that traces itself joins the job's trace.
	TraceParent string `json:"trace_parent,omitempty"`
}

// DefaultIdleTimeout stops a step that printed nothing for this long. An
// agent prints a line for every message and action. So only a hung agent, or
// a single tool call this long, stays quiet for this long.
const DefaultIdleTimeout = 15 * time.Minute

// PullRequestEnv names, to a run's steps, the number of the pull request that
// the job recorded. A run of a job with none does not have it.
const PullRequestEnv = "JIDOKA_PR"

// RunRequest is everything a runner needs to start one run. It carries no
// secrets beyond ForgeToken and the tokens in Read. The steps run in order in
// one empty workspace.
type RunRequest struct {
	RunID       string `json:"run_id"`
	JobID       string `json:"job_id"`
	ParentJobID string `json:"parent_job_id,omitempty"`
	MergeSHA    string `json:"merge_sha,omitempty"`
	Pipeline    string `json:"pipeline"`
	Repository  string `json:"repository"`
	Branch      string `json:"branch"`
	BaseBranch  string `json:"base_branch,omitempty"`
	// BaseSHA is the commit the job starts from in place of BaseBranch's tip,
	// such as the commit an eval job's original job started from. Steps get it
	// as JIDOKA_BASE_SHA and as JIDOKA_BASE_REF. Empty starts from the tip.
	BaseSHA string `json:"base_sha,omitempty"`
	// StartSHA is the commit that a forked job's new branch starts from. It is
	// the commit that the job it was forked from started from. Steps get it as
	// JIDOKA_START_SHA. They still diff against BaseBranch, which the job can
	// merge into its branch later. Empty for any other job.
	StartSHA string `json:"start_sha,omitempty"`
	// HeadSHA is set only for a merge gate run. It is the head of the job's
	// pull request that the runs before it left. The run checks it out and
	// judges it. Steps get it as JIDOKA_HEAD_SHA. The run restores no checkpoint
	// and saves none.
	HeadSHA string `json:"head_sha,omitempty"`
	// ReplayPR is set only for an eval job's merge gate run. It is the number
	// of the pull request that merged the work of the job the eval job
	// replays. That pull request holds the tests that work added. Steps get it
	// as JIDOKA_REPLAY_PR. No
	// other run gets it, so the agent an eval tries cannot look up the change
	// it is meant to make.
	ReplayPR int `json:"replay_pr,omitempty"`
	// PullRequest is the number of the pull request that the job recorded, or
	// 0 when it recorded none. Steps get it as JIDOKA_PR. A step that edits or
	// merges the job's pull request reads that one, and checks that its head
	// is still the job's branch.
	PullRequest int `json:"pull_request,omitempty"`
	// Issue names the issue the job works on, the way its pull request links
	// it. That is #12 in the job's own repository, owner/repo#12 in another,
	// or a tracker's identifier such as ENG-123. Steps get it as JIDOKA_ISSUE.
	// Empty when the job works on no issue, as an eval job never does.
	Issue string `json:"issue,omitempty"`
	// PartOf names, in the same forms as Issue, the issue the job's work is a
	// part of. The job's pull request must not close it. For a linked job, it
	// is the issue of the job that planned it. For a job that plans linked
	// jobs, it is the job's own issue. Steps get it as JIDOKA_PART_OF. A job
	// with it has no Issue.
	//
	// It is empty when there is none, or when the job's repository is public
	// and the planning job's repository is not.
	PartOf string `json:"part_of,omitempty"`
	// ParentJobURL links the job's parent job in the web app, for its pull
	// request to name. Steps get it as JIDOKA_PARENT_JOB_URL. Empty for a job
	// with no parent, and when the control plane has no public URL.
	ParentJobURL string `json:"parent_job_url,omitempty"`
	// JobURL links the job in the web app, for its pull request to name. Steps
	// get it as JIDOKA_JOB_URL. Empty for an eval job, and when the control
	// plane has no public URL.
	JobURL string `json:"job_url,omitempty"`
	// StartedBy is the person who started the job, for its commits and its pull
	// request to name. Nil when no person did, when they have no linked account
	// on Repository's forge, and for an eval job.
	StartedBy *StartedBy        `json:"started_by,omitempty"`
	Vars      map[string]string `json:"vars,omitempty"`
	Inputs    map[string]string `json:"inputs,omitempty"`
	Prompt    string            `json:"prompt"`
	// Files are the factory's agents, prompts, scripts and skills, by a path
	// FilePath matches, such as prompts/plan.md or skills/core/SKILL.md. They
	// are written to the control directory.
	Files         map[string]string `json:"files,omitempty"`
	Steps         []Step            `json:"steps"`
	TimeoutMillis int64             `json:"timeout_millis"`
	GitName       string            `json:"git_name"`
	GitEmail      string            `json:"git_email"`
	// ForgeKind is the kind of forge Repository is on, and ForgeAPIURL its
	// API root when the kind has no fixed one. An empty ForgeKind means the
	// kind follows from Repository's host.
	ForgeKind   string `json:"forge_kind,omitempty"`
	ForgeAPIURL string `json:"forge_api_url,omitempty"`
	// ForgeToken is the token for Repository. On GitHub, it is a short-lived
	// token for Repository alone when the control plane has a GitHub App. On
	// Forgejo, it is the bot's token. Without it, the runner uses GH_TOKEN.
	ForgeToken string `json:"forge_token,omitempty"`
	// AgentToken is the token the run's agents get for Repository, which only
	// reads: on GitHub, a short-lived one with the GitHub App's read
	// permissions. It is empty when the forge cannot make one, and then a
	// runner may use its own JIDOKA_READ_TOKEN, or its agents keep ForgeToken.
	AgentToken string `json:"agent_token,omitempty"`
	// Read are the other repositories the run may read, and never write to.
	Read []ReadRepository `json:"read,omitempty"`
	// Unreadable are the projects that a run in their home repository would
	// read, and does not. Either whoever the job acts for may not read them on
	// the forge, or the control plane got no token for them. Steps get them as UnreadableReposEnv,
	// so an agent can say what it could not see.
	Unreadable []string `json:"unreadable,omitempty"`
	// Siblings are the other linked jobs of the work a job in a home repository
	// planned, in the repositories the run may read. Only a linked job of that
	// work gets them. Steps get them as SiblingsEnv, and jidoka checkout --read
	// --branch clones the Branch of one.
	Siblings []Sibling `json:"siblings,omitempty"`
	// FailedCheck names the failed check that PR Steward sent this run to fix,
	// or is empty. The run's agent may say in CheckCauseFile why the check
	// failed. A cause other than CauseRegression ends the run after that step,
	// with nothing pushed. Steps get it as FailedCheckEnv.
	FailedCheck string `json:"failed_check,omitempty"`
	// ResumeFromStep, when set, runs checkout (if present), restores
	// Checkpoint, skips earlier steps, and executes from this step onward.
	ResumeFromStep string      `json:"resume_from_step,omitempty"`
	Checkpoint     *Checkpoint `json:"checkpoint,omitempty"`
	// PushGuard is what jidoka push checks the change against. Steps get it as
	// JIDOKA_PUSH_GUARD. Without it, jidoka push uses its own defaults.
	PushGuard *PushGuard `json:"push_guard,omitempty"`
	// PushAllowedBy is the person who let through the push that held the run
	// this one resumes. Only the step ResumeFromStep gets it, as
	// JIDOKA_PUSH_ALLOWED_BY, so a later step's push is checked again.
	PushAllowedBy string `json:"push_allowed_by,omitempty"`
	// Warm, when set, starts the run from a copy of its project's warm
	// workspace. See Warm.
	Warm *Warm `json:"warm,omitempty"`
	// Prices are the factory's prices.yaml. Steps get them as PricesEnv, so
	// an agent whose harness reports no cost is priced by its tokens.
	Prices []Price `json:"prices,omitempty"`
	// Budget is what the run may spend: what is left of its job's budget. Nil
	// sets no cap. A step that takes the run past it fails the run with
	// Completion.OverBudget.
	Budget *Budget `json:"budget,omitempty"`
}

// ReadRepository is a repository other than the job's own that a run may read.
// jidoka checkout clones the home repository to ReadDirectory, and
// jidoka checkout --read each of the others a step asks for.
type ReadRepository struct {
	Repository string `json:"repository"`
	// Commit is the one commit the run gets, with no history. The home
	// repository always has one. Empty is the tip of the default branch when a
	// step clones it.
	Commit string `json:"commit,omitempty"`
	// Home says this is the project's home repository. Every other one is a
	// project of the job's own repository, which is their home.
	Home bool `json:"home,omitempty"`
	// ForgeKind and ForgeAPIURL say how to reach its forge, which may be another
	// than the job's, as RunRequest's do for Repository.
	ForgeKind   string `json:"forge_kind,omitempty"`
	ForgeAPIURL string `json:"forge_api_url,omitempty"`
	// Token reads Repository. On GitHub, it is a short-lived token that can do
	// nothing else, when the control plane has a GitHub App. On Forgejo, it is
	// the bot's token, which can write too. Without it, the runner uses GH_TOKEN.
	Token string `json:"token,omitempty"`
}

// ReadDirectory is where a run keeps its clone of a repository it may only
// read. The clone is in its control directory, outside the workspace, so no
// commit and no checkpoint picks it up.
func ReadDirectory(control, repository string) string {
	return filepath.Join(control, "repositories", filepath.FromSlash(repository))
}

// Sibling is another linked job of the same work as the run's job. Either the
// job in the home repository started it, or such a job started it in turn.
type Sibling struct {
	JobID      string `json:"job_id"`
	Repository string `json:"repository"`
	Title      string `json:"title"`
	// State is the job's state, such as running, waiting or done.
	State string `json:"state"`
	// PullRequest is the number of the job's pull request, and
	// PullRequestState open, merged or closed. Both are empty before it has one.
	PullRequest      int    `json:"pull_request,omitempty"`
	PullRequestState string `json:"pull_request_state,omitempty"`
	// Branch is the job's branch while its pull request is open, the work that
	// is not merged yet. Empty before then, and after it merged or closed.
	Branch string `json:"branch,omitempty"`
}

// SiblingsEnv tells a step of the run's siblings, as a JSON list of Sibling. A
// run with none gets an empty value.
const SiblingsEnv = "JIDOKA_SIBLINGS"

var jobID = regexp.MustCompile(`^j_[0-9a-f]{16}$`)

// ValidateSibling checks a sibling's job and its branch, which git gets as an
// argument: the job's own branch, jidoka/ and its ID, or none.
func ValidateSibling(sibling Sibling) error {
	if sibling.Repository == "" || !jobID.MatchString(sibling.JobID) {
		return fmt.Errorf("sibling %q needs a job ID and a repository", sibling.JobID)
	}
	if sibling.Branch == "" {
		return nil
	}
	if sibling.Branch != "jidoka/"+sibling.JobID {
		return fmt.Errorf("sibling %s has branch %q, not its own", sibling.JobID, sibling.Branch)
	}
	return ValidateBaseBranch(sibling.Branch)
}

// BranchDirectory is where a run keeps its clone of a sibling's branch, beside
// the clones of ReadDirectory.
func BranchDirectory(control, repository, branch string) string {
	return filepath.Join(control, "branches", filepath.FromSlash(repository), filepath.FromSlash(branch))
}

// ValidateReadCommit checks the commit of a ReadRepository, which git gets as an
// argument: a full commit SHA, which only the home repository must have.
func ValidateReadCommit(read ReadRepository) error {
	if read.Commit == "" && read.Home {
		return errors.New("no commit to read")
	}
	return ValidateBaseSHA(read.Commit)
}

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

// ReadFailuresFile is where jidoka checkout --read --all leaves, in the control
// directory, why it could not clone a repository. It is a JSON object of
// reasons by repository name, with one for each repository it could not clone.
// jidoka agent tells its agent of them.
const ReadFailuresFile = "read-failures.json"

// WithoutTokens is the request with no token in it, for a runner to write to a
// file.
func (r RunRequest) WithoutTokens() RunRequest {
	r.ForgeToken, r.AgentToken = "", ""
	r.Read = slices.Clone(r.Read)
	for index := range r.Read {
		r.Read[index].Token = ""
	}
	return r
}

// WithTokens is the request with the tokens of fresh in place of its own. A
// repository fresh has no token for keeps the one it has.
func (r RunRequest) WithTokens(fresh RefreshedToken) RunRequest {
	if fresh.Token != "" {
		r.ForgeToken = fresh.Token
	}
	if fresh.Agent != "" {
		r.AgentToken = fresh.Agent
	}
	r.Read = slices.Clone(r.Read)
	for index, each := range r.Read {
		if token := fresh.Read[each.Repository]; token != "" {
			r.Read[index].Token = token
		}
	}
	return r
}

// StartedBy is a person's account on the forge of a job they started.
type StartedBy struct {
	// Login is the account's login now. Steps get it as StartedByEnv.
	Login string `json:"login"`
	// Email is the forge's no-reply address for the account, never the person's
	// own. Steps get it as StartedByEmailEnv.
	Email string `json:"email"`
	// From is how they started the job, such as "from the web app". Steps get it
	// as StartedFromEnv.
	From string `json:"from,omitempty"`
}

const (
	StartedByEnv      = "JIDOKA_STARTED_BY"
	StartedByEmailEnv = "JIDOKA_STARTED_BY_EMAIL"
	StartedFromEnv    = "JIDOKA_STARTED_FROM"
)

const fileName = `[A-Za-z0-9][A-Za-z0-9_.-]*`

// FilePath is the form of a factory file a run carries. It is a file in
// agents/, prompts/ or scripts/, or a file at any depth in one skill's folder
// under skills/, such as skills/core/playbooks/bug-fix.md.
var FilePath = regexp.MustCompile(`^((agents|prompts|scripts)/` + fileName + `|skills/` + fileName + `(/` + fileName + `)+)$`)

// ValidRunID reports whether value has the form run_ and 24 hex characters.
func ValidRunID(value string) bool {
	if len(value) != len("run_")+24 || !strings.HasPrefix(value, "run_") {
		return false
	}
	_, err := hex.DecodeString(strings.TrimPrefix(value, "run_"))
	return err == nil
}
