package ship

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
)

// ErrHeadMoved holds a pull request whose head is not the commit the review
// and merge gate judged, such as one pushed while they ran.
var ErrHeadMoved = errors.New("the pull request's head is not the commit the merge gate judged")

// ErrNoHandoff is jidoka merge run where the runner gave it no way to hand
// the pull request over: in a step whose command is more than jidoka merge.
var ErrNoHandoff = errors.New("jidoka merge can hand a pull request over only as a step's whole command")

// MergeOptions configures the merge step.
type MergeOptions struct {
	// Control is the control directory, where review.json, merge-gate.json,
	// verify.json and result.md live.
	Control string
	// Handoff is where the step hands the pull request to the runner, which
	// passes it to the control plane: the descriptor runnerv1.HandoffFDEnv
	// names.
	Handoff io.Writer
	// Branch is the job's branch, whose pull request is merged.
	Branch string
	// AutoMerge is JIDOKA_AUTO_MERGE: false leaves every pull request open.
	AutoMerge bool
	// WithoutReview merges with no review.json, for pipelines with no review
	// step. Otherwise a missing review leaves the pull request open.
	WithoutReview bool
	// RequireGate requires a valid merge-gate.json before auto-merging. When
	// false, a missing merge-gate.json is ignored for pipelines without a gate,
	// while a present merge-gate.json is always validated and enforced.
	RequireGate bool
	// Head is the commit the workspace has checked out, which the review
	// and merge gate judged. A pull request whose head is another commit
	// stays open. Empty skips the check.
	Head string
	// Forge and Repo are the job's repository and the forge it lives on.
	Forge forge.Step
	Repo  forge.RepoRef
	Log   io.Writer
}

// Merge hands the job's pull request to the control plane, which waits for its
// checks and merges it when auto-merge is on, the review accepted the change
// and every check passed. The step hands what it found to the runner and ends
// at once, so the runner's slot is free while CI runs. result.md says whether
// the pull request will merge or stays open, and why.
//
// A pull request that a person already merged or closed is recorded and not
// handed over. With no pull request, the step does nothing.
func Merge(ctx context.Context, options MergeOptions) error {
	if options.Log == nil {
		options.Log = io.Discard
	}
	pr, err := options.Forge.BranchPR(ctx, options.Repo, options.Branch)
	if err != nil {
		return fmt.Errorf("find the pull request: %w", err)
	}
	if pr == nil {
		// The publish step opened nothing, because the work needed no change.
		fmt.Fprintln(options.Log, "No pull request to merge")
		return nil
	}
	switch pr.State {
	case forge.PRMerged:
		fmt.Fprintf(options.Log, "Pull request #%d is already merged\n", pr.Number)
		return writeResult(options.Control, "Merged: "+pr.URL)
	case forge.PRClosed:
		fmt.Fprintf(options.Log, "Pull request #%d was closed without merging\n", pr.Number)
		return writeResult(options.Control, "Closed without merging: "+pr.URL)
	}
	request, gate, hasGate := shipRequest(options)
	request.Head = pr.HeadSHA
	if options.Head != "" && pr.HeadSHA != options.Head && request.Hold == "" {
		request.Hold = ErrHeadMoved.Error()
	}
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	if options.Handoff == nil {
		return ErrNoHandoff
	}
	if _, err := options.Handoff.Write(body); err != nil {
		return fmt.Errorf("hand the pull request over: %w", err)
	}
	reason := Blocker(options.AutoMerge, request)
	if hasGate {
		comment := FormatGateComment(gate, pr.HeadSHA, reason == "", reason)
		if shouldCommentGate(pr.Comments, comment, pr.HeadSHA) {
			if err := options.Forge.Comment(ctx, options.Repo, pr.Number, comment); err != nil {
				fmt.Fprintf(options.Log, "Could not post merge gate comment on pull request #%d: %v\n", pr.Number, err)
			}
		} else {
			fmt.Fprintf(options.Log, "Pull request #%d already has a merge gate comment for this outcome; skipping duplicate comment\n", pr.Number)
		}
		applyGateLabel(ctx, options, pr, gate, reason == "")
	}
	if reason != "" {
		fmt.Fprintf(options.Log, "Pull request #%d stays open: %s. Jidoka still watches its checks.\n", pr.Number, reason)
		return writeResult(options.Control, fmt.Sprintf("Left open: %s. %s", strings.TrimRight(reason, ". "), pr.URL))
	}
	fmt.Fprintf(options.Log, "Pull request #%d merges once its checks pass. Jidoka waits for them, not this runner.\n", pr.Number)
	return writeResult(options.Control, "Merges once its checks pass: "+pr.URL)
}

// shipRequest is what the step found: the review's verdict, the merge gate's
// judgment when present, or why the pull request must stay open. When the
// pipeline ran jidoka verify, every formal check must have passed at the
// workspace's head.
func shipRequest(options MergeOptions) (runnerv1.Ship, Gate, bool) {
	request := runnerv1.Ship{WithoutReview: options.WithoutReview}
	if !options.AutoMerge {
		request.Hold = "auto-merge is off"
	}
	review, err := ReadReview(options.Control)
	switch {
	case errors.Is(err, ErrNoReview) && options.WithoutReview:
	case err != nil:
		if request.Hold == "" {
			request.Hold = err.Error()
		}
	default:
		request.Verdict = review.Verdict
		if request.Hold == "" {
			request.Hold = mergeBlocker(review)
		}
	}
	verification, err := ReadVerification(options.Control)
	switch {
	case errors.Is(err, ErrNoVerification):
	case err != nil:
		if request.Hold == "" {
			request.Hold = err.Error()
		}
	default:
		if request.Hold == "" {
			request.Hold = verifyBlocker(verification, options.Head)
		}
	}
	gate, gateErr := ReadGate(options.Control)
	switch {
	case errors.Is(gateErr, ErrNoGate) && !options.RequireGate:
		return request, Gate{}, false
	case gateErr != nil:
		if request.Hold == "" {
			request.Hold = gateErr.Error()
		}
		return request, Gate{}, false
	default:
		request.MergeGateDecision = gate.Decision
		request.MergeGateRisk = gate.Risk
		request.MergeGateReason = gate.Reason
		if blocker := gateBlocker(gate); blocker != "" && request.Hold == "" {
			request.Hold = blocker
		}
		return request, gate, true
	}
}

// Blocker says why a pull request must stay open, or "" when it may merge
// once its checks pass. It needs auto-merge on and an accepted review, or no
// review at all in a pipeline without one. The control plane asks it again with
// its own github.auto_merge, so no step can merge what the settings forbid.
func Blocker(autoMerge bool, request runnerv1.Ship) string {
	if !autoMerge {
		return "auto-merge is off"
	}
	if request.Hold != "" {
		return request.Hold
	}
	if request.MergeGateDecision != "" || request.MergeGateRisk != "" {
		if blocker := gateBlocker(Gate{
			Decision: request.MergeGateDecision,
			Risk:     request.MergeGateRisk,
			Reason:   request.MergeGateReason,
		}); blocker != "" {
			return blocker
		}
	}
	switch {
	case request.Verdict == Accepted:
		return ""
	case request.Verdict == "" && request.WithoutReview:
		return ""
	case request.Verdict == "":
		return ErrNoReview.Error()
	default:
		return mergeBlocker(Review{Verdict: request.Verdict})
	}
}

func writeResult(control, text string) error {
	return os.WriteFile(filepath.Join(control, "result.md"), []byte(text+"\n"), 0o600)
}

// applyGateLabel attaches the current merge-gate outcome label to the pull
// request on a best-effort basis, creating the label if it does not yet exist
// and removing any stale merge-gate outcome labels from earlier runs.
func applyGateLabel(ctx context.Context, options MergeOptions, pr *forge.BranchPR, gate Gate, willAutoMerge bool) {
	name, color, description := GateLabel(gate, willAutoMerge, options.AutoMerge)
	if !slices.Contains(pr.Labels, name) {
		if err := options.Forge.EnsureLabel(ctx, options.Repo, forge.Label{Name: name, Color: color, Description: description}); err != nil {
			fmt.Fprintf(options.Log, "Could not create merge gate label %q: %v\n", name, err)
		}
		if err := options.Forge.AddLabel(ctx, options.Repo, pr.Number, name); err != nil {
			fmt.Fprintf(options.Log, "Could not label pull request #%d with %q: %v\n", pr.Number, name, err)
		}
	}
	for _, old := range pr.Labels {
		if old == name || !isGateLabel(old) {
			continue
		}
		if err := options.Forge.RemoveLabel(ctx, options.Repo, pr.Number, old); err != nil {
			fmt.Fprintf(options.Log, "Could not remove stale merge gate label %q from pull request #%d: %v\n", old, pr.Number, err)
		}
	}
}
