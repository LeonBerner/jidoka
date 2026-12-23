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

var ErrHeadMoved = errors.New("the pull request's head is not the commit the merge gate judged")

var ErrNoHandoff = errors.New("jidoka merge can hand a pull request over only as a step's whole command")

type MergeOptions struct {
	Control string
	// Handoff is where the step hands the pull request to the runner, which
	// passes it to the control plane: the descriptor runnerv1.HandoffFDEnv
	// names.
	Handoff io.Writer
	Branch  string
	// Base is the base branch of the job. Empty is the default branch.
	Base string
	// PR is the number of the pull request that the job recorded, or 0.
	PR        int
	AutoMerge bool
	// Fork is true in a forked job, whose pull request only a person merges.
	Fork bool
	// WithoutReview merges with no review.json, for pipelines with no review
	// step. Otherwise a missing review leaves the pull request open.
	WithoutReview bool
	// RequireGate requires a valid merge-gate.json before auto-merging. When
	// false, a missing one is ignored, while a present one is still enforced.
	RequireGate bool
	// Head is the commit that the workspace checked out, which the review
	// and merge gate judged. A pull request whose head is another commit
	// stays open. Empty skips the check.
	Head string
	// Secrets are the values to mask in what Jidoka posts and hands over.
	Secrets []string
	Forge   forge.Step
	Repo    forge.RepoRef
	Log     io.Writer
}

// The step ends at once, so the runner's slot is free while CI runs. A pull
// request that a person already merged or closed is recorded and not handed
// over.
func Merge(ctx context.Context, options MergeOptions) error {
	if options.Log == nil {
		options.Log = io.Discard
	}
	pr, err := jobPR(ctx, options.Forge, options.Repo, options.Branch, options.Base, options.PR)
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
	for _, text := range []*string{&gate.Reason, &request.MergeGateReason, &request.Hold} {
		*text = runnerv1.MaskSecrets(*text, options.Secrets...)
	}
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

// When the pipeline ran jidoka verify, every formal check must pass at the
// workspace's head.
func shipRequest(options MergeOptions) (runnerv1.Ship, Gate, bool) {
	request := runnerv1.Ship{WithoutReview: options.WithoutReview}
	switch {
	case options.Fork:
		request.Hold = "a person merges the pull request of a forked job"
	case !options.AutoMerge:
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

// Blocker says why a pull request must stay open, or "" when it may merge once
// its checks pass. The control plane asks it again with the
// project's own auto-merge, so no step can merge what the settings forbid.
func Blocker(autoMerge bool, request runnerv1.Ship) string {
	if request.Hold != "" {
		return request.Hold
	}
	if !autoMerge {
		return "auto-merge is off"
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

// applyGateLabel is best effort. It removes stale merge-gate labels from
// earlier runs.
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
