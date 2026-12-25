package ship

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

// StartGrace is how long checks have to appear, on a new pull request or on
// an updated branch, before a repository counts as having none. It is also
// how long an updated branch has to show its new head commit. And it is how
// long the forge has to finish computing mergeability when it reports
// MergeUnknown.
const StartGrace = 150 * time.Second

// PendingLimit is how long one check may stay pending before the pull request
// is left open for a person. It is longer than the 6 hours that a job on a
// hosted GitHub runner can take. It is shorter than the 24 hours after which
// GitHub and Forgejo cancel a job that no runner takes.
const PendingLimit = 12 * time.Hour

const maxBranchUpdates = 3

func isTransient(ctx context.Context, err error) bool {
	return ctx.Err() != nil || forge.IsTransient(err)
}

type Watch struct {
	// Hold says why the pull request must stay open once its checks pass, or
	// is empty when it may merge.
	Hold string `json:"hold,omitempty"`
	// Since is when the wait began for checks to appear, or for the branch
	// update in OldHead to show.
	Since time.Time `json:"since"`
	// Seen are the checks that passed before the last branch update. Each
	// must come back on the new head before the pull request may merge, or a
	// look that sees none would merge without CI.
	Seen []string `json:"seen,omitempty"`
	// OldHead is the head commit before the last branch update. Until the forge
	// reports a new head, gh still shows the old head's passed checks. The new
	// head counts as the update's only when it merges OldHead with a commit on
	// the base branch. The pull request's diff must also still make OldEdits.
	OldHead string `json:"old_head,omitempty"`
	// OldEdits is what the pull request's diff edited at OldHead, as editsOf
	// reduces it.
	OldEdits string `json:"old_edits,omitempty"`
	Updates  int    `json:"updates,omitempty"`
	// Head is the only head commit that may merge: the one the review saw,
	// or the one the last branch update made. A commit pushed after that
	// leaves the pull request for a person. It is empty only on a held watch,
	// since a hand-off that names no head is held (ErrNoHead).
	Head         string    `json:"head,omitempty"`
	BaseBranch   string    `json:"base_branch,omitempty"`
	UnknownSince time.Time `json:"unknown_since,omitzero"`
	// Rerun is a check to run again at Head, or the one run again until its
	// new result shows.
	Rerun  *Rerun `json:"rerun,omitempty"`
	Reruns int    `json:"reruns,omitempty"`
	// Queued is the head that waits in the merge queue, since Jidoka put it
	// there or found it there once every check passed. When the queue merges
	// the pull request at that head, the merge is Jidoka's.
	Queued string `json:"queued,omitempty"`
	// MergeSent is the head of a merge that Jidoka sent and got no answer
	// to. A pull request merged at that head is Jidoka's merge.
	MergeSent string `json:"merge_sent,omitempty"`
	// Pending has a clock for each check that the last look saw pending.
	Pending []PendingCheck `json:"pending,omitempty"`
}

// PendingCheck is a check by its name and its link, because two checks can
// share a name. Since is when a look first saw it pending.
type PendingCheck struct {
	Name  string    `json:"name"`
	Link  string    `json:"link,omitempty"`
	Since time.Time `json:"since"`
}

// ErrNoHead holds a handed-over pull request that names no head commit, so
// the control plane never merges whatever head the branch has by then.
var ErrNoHead = errors.New("the merge step named no head commit")

func NewWatch(autoMerge bool, request runnerv1.Ship, now time.Time) Watch {
	hold := Blocker(autoMerge, request)
	if hold == "" && request.Head == "" {
		hold = ErrNoHead.Error()
	}
	return Watch{Hold: hold, Since: now, Head: request.Head}
}

const (
	Waiting     = "waiting"
	Merged      = "merged"
	LeftOpen    = "left_open"
	CheckFailed = "check_failed"
	Settled     = "settled"
)

const (
	StewardCheckFailed   = "check_failed"
	StewardMergeConflict = "merge_conflict"
)

type Steward struct {
	Reason string
	Check  string
	Link   string
	Detail string
	PRURL  string
}

type Look struct {
	Outcome  string
	Watch    Watch
	MergeSHA string
	// Message tells the person what happened, or is empty when the run's own
	// result already said it.
	Message string
	Log     string
	// Steward is nil for outcomes that require a person, such as unreviewed
	// commits pushed after the review, missing human approval, or auto-merge being
	// off.
	Steward *Steward
}

// LookOnce never waits: a check still running returns Waiting. A failed check
// is CheckFailed whether or not the pull request may merge, so a pull request
// left for a person never hides one.
//
// A check that stays pending for PendingLimit leaves the pull request open for
// a person. PR Steward gets no fix run for it, because the check printed
// nothing to fix. A new run would wait for the same missing runner.
//
// The merge names the head commit whose checks passed, so the forge refuses any
// other. Only the head the review saw, or the one Jidoka's own branch update
// made from it, may merge.
//
// The first new head after a branch update counts as the update's only on two
// conditions. Its parents must be the old head and a commit on the base branch.
// The pull request's diff must also make the edits that it made at the old
// head.
//
// A pull request in the merge queue waits, and Jidoka never sends its merge
// again. When the queue merges it, the look is Merged with the queue's merge
// commit, and LookOnce deletes the branch. When the queue removes it, it is
// left open.
//
// LookOnce can return a non-nil error after it normalizes the watch. Then
// Look.Outcome equals Waiting with the updated Watch, so the caller persists it
// before it retries. A merge with no answer keeps its head in MergeSent. A
// later look that finds the pull request merged at that head returns Merged,
// not Settled, and deletes the branch.
func LookOnce(ctx context.Context, pull forge.Pull, watch Watch, now time.Time) (Look, error) {
	pr, err := pull.Read(ctx)
	if err != nil {
		return Look{}, err
	}
	if pr.State != forge.PROpen {
		if watch.Queued != "" && pr.State == forge.PRMerged && pr.HeadSHA == watch.Queued {
			return mergedAtItsHead(ctx, pull, pr, watch, "merged by the merge queue")
		}
		if watch.MergeSent != "" && pr.State == forge.PRMerged && pr.HeadSHA == watch.MergeSent {
			return mergedAtItsHead(ctx, pull, pr, watch, "merged")
		}
		return Look{Outcome: Settled}, nil
	}
	if watch.Queued != "" {
		switch {
		case pr.HeadSHA != watch.Queued:
			return leaveOpen(pr, "the branch has commits pushed after the review"), nil
		case pr.Queued:
			return waiting(watch), nil
		default:
			return leaveOpen(pr, "the merge queue of "+pull.Name()+" removed the pull request"), nil
		}
	}
	if watch.OldHead != "" {
		if pr.HeadSHA == "" || pr.HeadSHA == watch.OldHead {
			if now.Sub(watch.Since) >= StartGrace {
				return leaveOpen(pr, "the pull request did not move to the updated branch"), nil
			}
			return waiting(watch), nil
		}
		updated, err := fromUpdate(ctx, pull, pr.HeadSHA, watch.OldHead)
		if err != nil {
			if isTransient(ctx, err) {
				return waiting(watch), err
			}
			return leaveOpen(pr, "the commit the branch update made could not be read: "+err.Error()), nil
		}
		if !updated {
			return leaveOpen(pr, "the branch has commits pushed after Jidoka updated it"), nil
		}
		diff, err := pull.Diff(ctx)
		if err != nil {
			if isTransient(ctx, err) {
				return waiting(watch), err
			}
			return leaveOpen(pr, "the pull request's diff could not be read after the branch update: "+err.Error()), nil
		}
		if editsOf(diff) != watch.OldEdits {
			return leaveOpen(pr, "the pull request's diff changed after Jidoka updated the branch"), nil
		}
		watch.OldHead, watch.OldEdits, watch.Since, watch.Head, watch.UnknownSince = "", "", now, pr.HeadSHA, time.Time{}
	}
	if watch.Head != "" && pr.HeadSHA != watch.Head {
		return leaveOpen(pr, "the branch has commits pushed after the review"), nil
	}
	if pr.MergeState == forge.MergeConflicting {
		return mergeConflict(pr, baseConflictMessage(watch.BaseBranch)), nil
	}
	if watch.Rerun != nil && watch.Rerun.At.IsZero() {
		return askRerun(ctx, pull, pr, watch, now)
	}
	checks, err := pull.Checks(ctx)
	if err != nil {
		return waiting(watch), err
	}
	watch.Pending = pendingSince(watch.Pending, checks, now)
	names := make([]string, len(checks))
	pending := 0
	for i, check := range checks {
		names[i] = check.Name
		if watch.Rerun != nil && check.Name == watch.Rerun.Check {
			if !rerunNotStarted(watch.Rerun, check) {
				// The forge shows the new run, so the next failure is its own.
				watch.Rerun = nil
			} else if now.Sub(watch.Rerun.At) < StartGrace {
				pending++
				continue
			} else {
				return leaveOpen(pr, fmt.Sprintf("check %q did not start again", check.Name)), nil
			}
		}
		if check.State == forge.CheckCancelled {
			if look, ran, err := rerunCancelled(ctx, pull, watch, check, now); ran || err != nil {
				return look, err
			}
		}
		switch check.State {
		case forge.CheckFail, forge.CheckCancelled:
			failed := &CheckFailedError{Check: check.Name, Link: check.Link}
			return Look{
				Outcome: CheckFailed,
				// The watch as it stood, for a check run again later to
				// go back to.
				Watch:   watch,
				Message: fmt.Sprintf("Left open: %s. %s", failed.Error(), pr.URL),
				Log:     failed.Error(),
				Steward: &Steward{
					Reason: StewardCheckFailed,
					Check:  check.Name,
					Link:   check.Link,
					Detail: failed.Error(),
					PRURL:  pr.URL,
				},
			}, nil
		case forge.CheckPending:
			pending++
		}
	}
	for _, check := range watch.Pending {
		if now.Sub(check.Since) >= PendingLimit {
			return leaveOpen(pr, check.stuck()), nil
		}
	}
	required, err := pull.RequiredChecks(ctx)
	if err != nil {
		return waiting(watch), err
	}
	missing := absent(watch.Seen, names)
	notRun := slices.DeleteFunc(forge.NotRun(required, checks), func(name string) bool { return slices.Contains(missing, name) })
	switch {
	case pending > 0:
		// Keep waiting while any check still runs. Advance Since when checks seen
		// before or required checks did not register yet, such as an aggregator
		// job that depends on upstream jobs. Then StartGrace does not expire
		// before those upstream checks finish.
		if len(missing) > 0 || len(notRun) > 0 {
			watch.Since = now
		}
		return waiting(watch), nil
	case len(checks) == 0 || len(missing) > 0 || len(notRun) > 0:
		if now.Sub(watch.Since) < StartGrace {
			return waiting(watch), nil
		}
		if len(missing) > 0 {
			return leaveOpen(pr, (&missingChecksError{Checks: missing}).Error()), nil
		}
		if len(notRun) > 0 {
			return leaveOpen(pr, (&missingChecksError{Checks: notRun, Required: true}).Error()), nil
		}
		// No checks started in all that time, so there are none to wait for.
	}
	if watch.Hold != "" {
		// The run's result already said why it stays open.
		return Look{Outcome: LeftOpen, Log: "checks passed; left open: " + watch.Hold}, nil
	}
	if pr.MergeState == forge.MergeUnknown && !pr.Queued {
		return waitForMergeState(pull, pr, watch, now), nil
	}
	// The tripwire in the run looked at the workspace its agents had in hand.
	// This one reads the forge's own diff, before a merge or a branch update.
	// The merge names watch.Head, so a head that moves after the read never
	// merges.
	diff, err := pull.Diff(ctx)
	if err != nil {
		if isTransient(ctx, err) {
			return waiting(watch), err
		}
		return leaveOpen(pr, "the tripwire could not read the pull request's diff: "+err.Error()), nil
	}
	if findings := TripwireFindings(diff); len(findings) > 0 {
		return leaveOpen(pr, "Tripwire: "+strings.Join(findings, "; ")), nil
	}
	if pr.Queued {
		// Someone put the head in the queue before Jidoka did.
		watch.Queued = pr.HeadSHA
		return Look{Outcome: Waiting, Watch: watch, Log: "waits in the merge queue"}, nil
	}
	if pr.MergeState != forge.MergeBehind {
		merged, err := pull.Merge(ctx, watch.Head)
		if err == nil && merged.Queued {
			watch.Queued = watch.Head
			return Look{Outcome: Waiting, Watch: watch, Log: "put in the merge queue"}, nil
		}
		if err == nil {
			return Look{Outcome: Merged, MergeSHA: merged.MergeSHA, Message: "Merged: " + pr.URL, Log: "merged"}, nil
		}
		if isTransient(ctx, err) {
			watch.MergeSent = watch.Head
			return waiting(watch), err
		}
		refused := pull.Name() + " refused the merge: " + err.Error()
		// Another pull request can land between the look and the merge,
		// which leaves this branch behind. Look again, and update the branch
		// if that is why the forge refused.
		if pr, err = pull.Read(ctx); err != nil {
			return waiting(watch), err
		}
		if pr.State != forge.PROpen {
			return Look{Outcome: Settled}, nil
		}
		if pr.HeadSHA != watch.Head {
			return leaveOpen(pr, "the branch has commits pushed after the review"), nil
		}
		if pr.MergeState == forge.MergeConflicting {
			return mergeConflict(pr, baseConflictMessage(watch.BaseBranch)), nil
		}
		if pr.MergeState == forge.MergeUnknown {
			return waitForMergeState(pull, pr, watch, now), nil
		}
		if pr.MergeState != forge.MergeBehind {
			return leaveOpen(pr, refused), nil
		}
	}
	if watch.Updates == maxBranchUpdates {
		return leaveOpen(pr, baseBehindMessage(watch.BaseBranch)), nil
	}
	if err := pull.UpdateBranch(ctx); err != nil {
		if isTransient(ctx, err) {
			return waiting(watch), err
		}
		updateDetail := pull.Name() + " could not update the branch: " + err.Error()
		if forge.IsConflict(err) {
			latest, readErr := pull.Read(ctx)
			if readErr != nil {
				return waiting(watch), readErr
			}
			if latest.State != forge.PROpen {
				return Look{Outcome: Settled}, nil
			}
			if watch.Head != "" && latest.HeadSHA != watch.Head {
				return leaveOpen(latest, "the branch has commits pushed after the review"), nil
			}
			pr = latest
			result := leaveOpen(pr, updateDetail)
			result.Steward = &Steward{
				Reason: StewardMergeConflict,
				Detail: err.Error(),
				PRURL:  pr.URL,
			}
			return result, nil
		}
		return leaveOpen(pr, updateDetail), nil
	}
	next := Watch{Hold: watch.Hold, Since: now, Seen: names, OldHead: pr.HeadSHA, OldEdits: editsOf(diff), Updates: watch.Updates + 1, Head: watch.Head, BaseBranch: watch.BaseBranch}
	return Look{Outcome: Waiting, Watch: next, Log: "updated the branch"}, nil
}

// A queue leaves the branch, and a merge with no answer may leave it too, so
// mergedAtItsHead deletes it. A branch that cannot be deleted does not undo
// the merge.
func mergedAtItsHead(ctx context.Context, pull forge.Pull, pr forge.PullRequest, watch Watch, log string) (Look, error) {
	look := Look{Outcome: Merged, MergeSHA: pr.MergeSHA, Message: "Merged: " + pr.URL, Log: log}
	if err := pull.DeleteBranch(ctx); err != nil {
		if isTransient(ctx, err) {
			return waiting(watch), err
		}
		look.Log += "; the branch could not be deleted: " + err.Error()
	}
	return look, nil
}

func baseConflictMessage(baseBranch string) string {
	if baseBranch != "" {
		return fmt.Sprintf("the branch has merge conflicts with base branch %q", baseBranch)
	}
	return "the branch has merge conflicts with the base branch"
}

func baseBehindMessage(baseBranch string) string {
	if baseBranch != "" {
		return fmt.Sprintf("the branch fell behind base branch %q three times", baseBranch)
	}
	return "the branch fell behind the base branch three times"
}

// The parents of a branch update's merge commit are old and a commit on the
// base branch, and nothing else.
func fromUpdate(ctx context.Context, pull forge.Pull, head, old string) (bool, error) {
	parents, err := pull.Parents(ctx, head)
	if err != nil {
		return false, err
	}
	at := slices.Index(parents, old)
	if len(parents) != 2 || at < 0 {
		return false, nil
	}
	return pull.OnBase(ctx, parents[1-at])
}

// editsOf is a digest of the edits that a pull request's diff makes. For each
// file, it holds the file's header lines, which name it and its mode. Then it
// holds the file's removed and added lines in order, with a mark between two
// that an unchanged line or a hunk header separates. Merging the base into the
// branch without a conflict keeps these.
//
// That merge can change line numbers, unchanged lines, blob ids and a rename's
// similarity, so the digest leaves those out. The exception is a binary file's
// blob ids, the only part of the diff that shows what it holds.
func editsOf(diff string) string {
	sum := sha256.New()
	// Each part is written after its length, so no two lists of parts write
	// the same bytes, and the empty part can mark a gap.
	write := func(part string) {
		sum.Write(binary.BigEndian.AppendUint64(nil, uint64(len(part))))
		io.WriteString(sum, part)
	}
	// edited is set once the file has a removed or added line. gap is set once
	// an unchanged line or a hunk header follows the last one.
	edited, gap, index := false, false, ""
	for kind, raw := range contract.DiffLines(diff) {
		line := strings.TrimRight(raw, "\r\n")
		switch {
		case kind == contract.AddedLine, kind == contract.RemovedLine:
			if gap {
				write("")
			}
			write(raw)
			edited, gap = true, false
		case kind == contract.NoNewlineLine:
			if edited && !gap {
				write(raw)
			}
		case kind == contract.UnchangedLine, strings.HasPrefix(line, "@@ "):
			gap = edited
		case strings.HasPrefix(line, "index "):
			index = raw
		case strings.HasPrefix(line, "similarity index "), strings.HasPrefix(line, "dissimilarity index "):
		case strings.HasPrefix(line, "Binary files "), line == "GIT binary patch":
			write(index)
			write(raw)
		default:
			write(raw)
			edited, gap, index = false, false, ""
		}
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// pendingSince keeps the clock of each check that is still pending and starts
// one for each other pending check. A check that is not pending, is gone or has
// a new link loses its clock. The order of the clocks does not follow the
// forge's list, so a look that finds nothing new leaves the watch as it was.
func pendingSince(clocks []PendingCheck, checks []forge.Check, now time.Time) []PendingCheck {
	var kept []PendingCheck
	for _, clock := range clocks {
		if slices.Contains(checks, forge.Check{Name: clock.Name, State: forge.CheckPending, Link: clock.Link}) {
			kept = append(kept, clock)
		}
	}
	for _, check := range checks {
		if check.State == forge.CheckPending && !slices.ContainsFunc(kept, func(clock PendingCheck) bool {
			return clock.Name == check.Name && clock.Link == check.Link
		}) {
			kept = append(kept, PendingCheck{Name: check.Name, Link: check.Link, Since: now})
		}
	}
	return kept
}

func (c PendingCheck) stuck() string {
	reason := fmt.Sprintf("check %q stayed pending for %d hours", c.Name, int(PendingLimit.Hours()))
	if c.Link != "" {
		reason += ": " + c.Link
	}
	return reason
}

func waiting(watch Watch) Look { return Look{Outcome: Waiting, Watch: watch} }

func waitForMergeState(pull forge.Pull, pr forge.PullRequest, watch Watch, now time.Time) Look {
	if watch.UnknownSince.IsZero() {
		watch.UnknownSince = now
	}
	if now.Sub(watch.UnknownSince) >= StartGrace {
		return leaveOpen(pr, pull.Name()+" did not finish computing whether the pull request can be merged")
	}
	return waiting(watch)
}

func leaveOpen(pr forge.PullRequest, reason string) Look {
	reason = strings.TrimRight(reason, ". ")
	return Look{Outcome: LeftOpen, Message: fmt.Sprintf("Left open: %s. %s", reason, pr.URL), Log: "left open: " + reason}
}

func mergeConflict(pr forge.PullRequest, detail string) Look {
	result := leaveOpen(pr, detail)
	result.Steward = &Steward{
		Reason: StewardMergeConflict,
		Detail: detail,
		PRURL:  pr.URL,
	}
	return result
}

type CheckFailedError struct{ Check, Link string }

func (err *CheckFailedError) Error() string {
	if err.Link != "" {
		return fmt.Sprintf("check %q failed: %s", err.Check, err.Link)
	}
	return fmt.Sprintf("check %q failed", err.Check)
}

// Required checks are those of the base branch's rules. The others are
// checks that ran before the branch update.
type missingChecksError struct {
	Checks   []string
	Required bool
}

func (err *missingChecksError) Error() string {
	quoted := make([]string, len(err.Checks))
	for i, name := range err.Checks {
		quoted[i] = strconv.Quote(name)
	}
	if err.Required {
		return fmt.Sprintf("the required checks %s did not start", strings.Join(quoted, ", "))
	}
	return fmt.Sprintf("the checks %s did not start on the updated branch", strings.Join(quoted, ", "))
}

func absent(want, have []string) []string {
	var missing []string
	for _, name := range want {
		if !slices.Contains(have, name) {
			missing = append(missing, name)
		}
	}
	return missing
}
