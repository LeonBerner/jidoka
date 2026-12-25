// Package contract is what a step and Jidoka agree on. It names the variables and
// files of a step, and it reads what a step wrote. The commands in a step, the
// runner and the control plane share it.
package contract

import "path/filepath"

// The files in the control directory. A step can write any of them.
const (
	PromptFile = "prompt.md"
	// ResultFile holds the summary of the run's report.
	ResultFile = "result.md"
	RouteFile  = "route.json"
	ReviewFile = "review.json"
	// FirstReviewFile is the review revise.sh set aside, with the reviser's
	// marks, before it had the change reviewed again.
	FirstReviewFile = "first-review.json"
	AssumptionsFile = "assumptions.md"
	GateFile        = "merge-gate.json"
	HoldoutFile     = "holdout.json"
	ChecksFile      = "checks.json"
	VerifyFile      = "verify.json"
	UsageFile       = "usage.json"
	// CheckCauseFile is where the agent of a run sent to fix a failed check says
	// why the check failed.
	CheckCauseFile = "check-cause.json"
	// LinkedJobsFile is the file a planning step usually writes for a trigger
	// step with from: the linked jobs to start. A checkpoint keeps it, because a
	// gate usually comes between the step that writes it and the trigger.
	LinkedJobsFile = "jobs.json"
	// PatchFile is where a step leaves the job's change when it could not push
	// it. jidoka push writes it.
	PatchFile = "change.patch"
	// PushHeldFile is where jidoka push leaves a runnerv1.PushHeld when it holds
	// a push.
	PushHeldFile = "push-held.json"
	// ReadFailuresFile is where jidoka checkout --read --all leaves why it could
	// not clone a repository. It is a JSON object of reasons by repository name,
	// with one for each repository it could not clone. jidoka agent tells its
	// agent of them.
	ReadFailuresFile = "read-failures.json"
	// RetryAtFile is where a step that exits ExitUsageLimit leaves when to try
	// again, an RFC 3339 time.
	RetryAtFile = "retry-at"
	// ReviewHistoryFile is where a run finds the reviews that the runs of its
	// job before it reported, among its Files. It is prompts/, which no step of
	// a sandboxed run can change. Nothing that decides a merge reads it.
	ReviewHistoryFile = "prompts/review-history.json"

	ScreenshotsDir = "screenshots"
)

// ExitUsageLimit is the exit status, EX_TEMPFAIL from sysexits.h, of a step
// that stopped because a harness hit its usage limit. jidoka agent exits
// with it when its agent reported one. Any other step exits with it and
// leaves RetryAtFile to ask for the same retry.
const ExitUsageLimit = 75

// ReadDirectory is where a run keeps its clone of a repository it may only
// read. The clone is in its control directory, outside the workspace, so no
// commit and no checkpoint picks it up.
func ReadDirectory(control, repository string) string {
	return filepath.Join(control, "repositories", filepath.FromSlash(repository))
}

// BranchDirectory is where a run keeps its clone of a sibling's branch, beside
// the clones of ReadDirectory.
func BranchDirectory(control, repository, branch string) string {
	return filepath.Join(control, "branches", filepath.FromSlash(repository), filepath.FromSlash(branch))
}
