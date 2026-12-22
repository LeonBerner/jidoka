package runnerv1

import (
	"errors"
	"regexp"
	"time"
)

var validControlFileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// ValidControlFileName reports whether name is a safe single-segment filename
// inside $JIDOKA_DIR (no slashes, no leading dot, no path traversal).
func ValidControlFileName(name string) bool { return validControlFileName.MatchString(name) }

// StepsHarness is the one kind of run: a pipeline's steps. A runner that does not
// offer it is an older runner that cannot run steps.
const StepsHarness = "steps"

// Completion ends a run. Error says why a run has no report. Patch is the
// change a step saved when it could not push it, so it can be recovered
// without running the job again.
type Completion struct {
	RunID  string        `json:"run_id"`
	State  string        `json:"state"`
	Report *Report       `json:"report,omitempty"`
	Tokens *int64        `json:"tokens,omitempty"`
	Cost   *float64      `json:"cost,omitempty"`
	Error  string        `json:"error,omitempty"`
	Stages []StageResult `json:"stages,omitempty"`
	Patch  []byte        `json:"patch,omitempty"`
	// Ship asks the control plane to see the job's pull request through its
	// checks, and to merge it when Ship allows. The runner is free once the
	// run ends, so no runner waits on CI.
	Ship *Ship `json:"ship,omitempty"`
	// FailedStep names the step that failed or timed out, when any.
	FailedStep string `json:"failed_step,omitempty"`
	// GateStep names the gate step that paused the run, when State is `waiting`.
	GateStep string `json:"gate_step,omitempty"`
	// GateDetails holds the optional details file body read at a gate step.
	GateDetails string `json:"gate_details,omitempty"`
	// Checkpoint carries workspace commits, uncommitted changes and control
	// files. The runner saves them when a step after checkout fails or pauses
	// at a gate, so the job can resume from a later step.
	Checkpoint *Checkpoint `json:"checkpoint,omitempty"`
	// Warm is how a run whose request had Warm started. It is empty for one
	// without.
	Warm     WarmOutcome      `json:"warm,omitempty"`
	Triggers []TriggerRequest `json:"triggers,omitempty"`
	// Change is what the job's branch held beyond the commit it started from
	// when the run ended. It is nil when the workspace had no git repository.
	Change *Change `json:"change,omitempty"`
	// LessonGroups is what the run left in LessonGroupsFile, at most
	// MaxControlFileBytes, when it succeeded. Only a lessons pass's is read.
	LessonGroups string `json:"lesson_groups,omitempty"`
	// Route is the route.json the run's agent left, whatever way the run ended.
	// It is nil when the run left none.
	Route *Route `json:"route,omitempty"`
	// CheckCause is why the failed check the run was sent to fix failed, as
	// its agent said in CheckCauseFile, when that ended the run. It is nil
	// for any other end.
	CheckCause *CheckCause `json:"check_cause,omitempty"`
	// Reviews are the reviews the run's steps left in review.json, oldest
	// first, whatever way the run ended, with what was done about each.
	Reviews []Review `json:"reviews,omitempty"`
	// Holdout is the holdout.json jidoka holdout left, whatever way the run ended.
	// It is nil when the run left none, or none that is valid. The control
	// plane keeps it only from an eval job's merge gate run.
	Holdout *Holdout `json:"holdout,omitempty"`
	// Score is the score.json the run's steps left, whatever way the run ended.
	// It is nil when the run left none, or none that is valid. The control
	// plane keeps it only from a job that a merge started.
	Score *Score `json:"score,omitempty"`
	// PushHeld is the push-held.json the failed step left, so the job waits for
	// a person instead of retrying. It is nil for any other end.
	PushHeld *PushHeld `json:"push_held,omitempty"`
	// UsageLimit is the usage limit that stopped the failed step, which exited
	// ExitUsageLimit. The job waits for the limit to reset and resumes at that
	// step. It is nil for any other end.
	UsageLimit *UsageLimit `json:"usage_limit,omitempty"`
	// OverBudget is the cap a step went past, which failed the run at that
	// step. Its scope is the step's own budget or the run's, ScopeJob. It is
	// nil for any other end.
	OverBudget *OverBudget `json:"over_budget,omitempty"`
}

// Change is the committed difference between a job's branch and the commit it
// started from. That commit is the job's base commit when it has one, and else
// the merge base of HEAD and the run's base branch. Uncommitted work is not in
// it.
type Change struct {
	BaseSHA   string `json:"base_sha"`
	Files     int    `json:"files"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
}

// Validate reports a change that no git could measure: a base that is not a
// full commit SHA, or a count below zero.
func (c Change) Validate() error {
	if c.BaseSHA == "" {
		return errors.New("change has no base commit")
	}
	if err := ValidateBaseSHA(c.BaseSHA); err != nil {
		return err
	}
	if c.Files < 0 || c.Additions < 0 || c.Deletions < 0 {
		return errors.New("change counts must not be negative")
	}
	return nil
}

// TriggerRequest records a trigger step that ran: the pipeline it starts, or,
// for a step with from, the entries its control file held. The control plane
// creates the linked jobs when the run completes or pauses at a gate, so
// sandboxed runners never call the API mid-run.
type TriggerRequest struct {
	Step     string            `json:"step"`
	Pipeline string            `json:"pipeline,omitempty"`
	Vars     map[string]string `json:"vars,omitempty"`
	Jobs     []LinkedJob       `json:"jobs,omitempty"`
}

// CheckpointControlFiles lists the $JIDOKA_DIR control files persisted in a
// failure checkpoint and restored when retrying from a step.
var CheckpointControlFiles = []string{
	"review.json",
	"first-review.json",
	"assumptions.md",
	"merge-gate.json",
	"route.json",
	LinkedJobsFile,
}

// Checkpoint is the workspace state saved when a step after checkout fails or
// pauses at a gate, bounded to MaxPatchBytes in total payload size.
type Checkpoint struct {
	FailedStep   string            `json:"failed_step"`
	HeadSHA      string            `json:"head_sha,omitempty"`
	BaseRef      string            `json:"base_ref,omitempty"`
	BaseSHA      string            `json:"base_sha,omitempty"`
	Patch        []byte            `json:"patch,omitempty"`
	Worktree     []byte            `json:"worktree,omitempty"`
	ControlFiles map[string]string `json:"control_files,omitempty"`
}

func (c *Checkpoint) SizeBytes() int {
	if c == nil {
		return 0
	}
	total := len(c.FailedStep) + len(c.HeadSHA) + len(c.BaseRef) + len(c.BaseSHA) + len(c.Patch) + len(c.Worktree)
	for name, body := range c.ControlFiles {
		total += len(name) + len(body)
	}
	return total
}

// Ship is what the merge step found, which decides whether the control plane
// may merge the pull request once its checks pass. The control plane also
// requires the project's auto-merge, whatever a step says.
type Ship struct {
	// Verdict is the verdict in review.json, or empty when there was none.
	Verdict string `json:"verdict,omitempty"`
	// WithoutReview means the pipeline has no review step, so no verdict is
	// needed.
	WithoutReview bool `json:"without_review,omitempty"`
	// Hold says why the pull request must stay open, such as an invalid
	// review.json. Its checks are still watched, so a failed one fails the job.
	Hold string `json:"hold,omitempty"`
	// Head is the pull request's head commit when the step ran, after the
	// review. Only that commit, or one the control plane's own branch update
	// made from it, may merge.
	Head string `json:"head,omitempty"`
	// MergeGateDecision, MergeGateRisk and MergeGateReason carry the judgment
	// from merge-gate.json when the merge-gate step produced a valid verdict.
	MergeGateDecision string `json:"merge_gate_decision,omitempty"`
	MergeGateRisk     string `json:"merge_gate_risk,omitempty"`
	MergeGateReason   string `json:"merge_gate_reason,omitempty"`
}

const (
	// PatchFile is where a step leaves the job's change, in the control
	// directory, when it could not push it. jidoka push writes it.
	PatchFile = "change.patch"
	// MaxPatchBytes caps a saved patch. A larger one is not kept.
	MaxPatchBytes = 4 << 20
	// MaxControlFileBytes caps a single control file read from $JIDOKA_DIR
	// (such as result.md or a gate's details file).
	MaxControlFileBytes = 64 << 10
)

// RefreshedToken is a new forge token for a run's repository, for a runner whose
// run outlasts the one it started with.
type RefreshedToken struct {
	Token string `json:"token"`
	// Agent is a new RunRequest.AgentToken, or empty when the run has none.
	Agent string `json:"agent,omitempty"`
	// Read is a new token for each repository of RunRequest.Read, by its name.
	// One the control plane has no new token for is left out, and the run goes on
	// with the token it has.
	Read map[string]string `json:"read,omitempty"`
}

// StageSkipped is the state of a stage that never ran, because an earlier
// stage ended the run or was skipped when resuming from a checkpoint.
// StageWaiting is the state of a gate stage that paused the run for approval.
const (
	StageSkipped        = "skipped"
	StageWaiting        = "waiting"
	StageOutcomeResumed = "resumed"
)

// StageResult is what one stage of a run produced. State is a runner state or
// StageSkipped. Outcome is the report outcome of an agent stage.
type StageResult struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	State   string   `json:"state"`
	Outcome string   `json:"outcome,omitempty"`
	Tokens  *int64   `json:"tokens,omitempty"`
	Cost    *float64 `json:"cost,omitempty"`
	// CostUnknown is true when an agent in the step reports no cost, so Cost,
	// when set, is only part of what the step spent.
	CostUnknown bool `json:"cost_unknown,omitempty"`
	// StartedAt is when the runner started the step. It is zero for a step
	// that never ran.
	StartedAt      time.Time `json:"started_at,omitzero"`
	DurationMillis int64     `json:"duration_millis,omitempty"`
	Error          string    `json:"error,omitempty"`
	// Agents are the factory agents the step ran, in order.
	Agents []Agent `json:"agents,omitempty"`
}

// Agent names one of the factory's agents and what runs it, and says what it
// did. Model, Effort and Advisor are empty when the agent leaves them to its
// harness. The rest is evidence for the job's trace: names, times and token
// counts, never a prompt or a tool's input or output.
type Agent struct {
	Name    string `json:"name"`
	Harness string `json:"harness"`
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
	Advisor string `json:"advisor,omitempty"`
	// StartedAt and EndedAt bound the agent's process. EndedAt is zero when
	// the agent did not get to end, such as when its step was stopped.
	StartedAt time.Time `json:"started_at,omitzero"`
	EndedAt   time.Time `json:"ended_at,omitzero"`
	// InputTokens counts every input token, cached ones included, and
	// OutputTokens every output token, as the harness reported them. Each is
	// nil when the harness reported no split.
	InputTokens  *int64 `json:"input_tokens,omitempty"`
	OutputTokens *int64 `json:"output_tokens,omitempty"`
	// CachedInputTokens counts the input tokens read from the provider's
	// cache, which InputTokens includes. It is nil when the harness reported
	// none apart.
	CachedInputTokens *int64 `json:"cached_input_tokens,omitempty"`
	// ContextTokens estimates what Jidoka put into the agent's context before
	// its task, at four bytes a token. That is its instructions, the router
	// skill, and the repository's CLAUDE.md and AGENTS.md. It is zero when
	// nothing measured it.
	ContextTokens int64 `json:"context_tokens,omitempty"`
	// Tools are the agent's first MaxToolCalls tool calls, in the order they
	// started. ToolsDropped counts the calls after those.
	Tools        []ToolCall `json:"tools,omitempty"`
	ToolsDropped int        `json:"tools_dropped,omitempty"`
	// Repeats are the agent's first MaxToolRepeats runs of one tool call
	// that kept getting the same result, in the order they were found.
	Repeats []ToolRepeat `json:"repeats,omitempty"`
}

// MaxToolRepeats caps the repeats one agent reports.
const MaxToolRepeats = 32

// ToolRepeat is a tool call an agent made Count times in a row with the same
// input. Each time, the call got the same result, other calls in between
// aside. Failed says the result was an error. It never holds the input or the result.
type ToolRepeat struct {
	Name   string `json:"name"`
	Count  int    `json:"count"`
	Failed bool   `json:"failed,omitempty"`
}

func ContextTokens(agents []Agent) int64 {
	var total int64
	for _, agent := range agents {
		total += agent.ContextTokens
	}
	return total
}

// MaxToolCalls caps the tool calls one agent reports, so a long session does
// not swell its run's completion.
const MaxToolCalls = 512

// ToolCall is one tool an agent called. EndedAt is zero when no result came
// back. Failed says the tool reported an error, never what the error said.
type ToolCall struct {
	Name      string    `json:"name"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at,omitzero"`
	Failed    bool      `json:"failed,omitempty"`
}

// Totals adds up the tokens and cost the stages reported. It returns nil for
// each that no stage reported.
func Totals(stages []StageResult) (*int64, *float64) {
	var tokens *int64
	var cost *float64
	for _, stage := range stages {
		if stage.Tokens != nil {
			if tokens == nil {
				tokens = new(int64)
			}
			*tokens += *stage.Tokens
		}
		if stage.Cost != nil {
			if cost == nil {
				cost = new(float64)
			}
			*cost += *stage.Cost
		}
	}
	return tokens, cost
}
