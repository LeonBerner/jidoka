package ship

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
)

// MaxReruns is how many times Jidoka runs checks of one head again, flaky and
// cancelled ones together. A branch update makes a new head, which starts the
// count afresh.
const MaxReruns = 2

// Rerun is a failed check that Jidoka runs again at the watch's head, with no
// push. Jidoka runs a cancelled check again before any agent looks at it. It
// runs a failed one again only once a PR Steward run's agent said it is flaky.
type Rerun struct {
	Check string `json:"check"`
	Link  string `json:"link,omitempty"`
	// Flaky says an agent said the check is flaky, with Evidence, and that the
	// failure is in Paths, which may be empty.
	Flaky    bool     `json:"flaky,omitempty"`
	Evidence string   `json:"evidence,omitempty"`
	Paths    []string `json:"paths,omitempty"`
	// At is when the forge was asked to run the check again, or zero until it
	// is asked.
	At time.Time `json:"at,omitzero"`
}

// RerunFlaky is watch, as it was when check failed, with the check to run
// again. The check runs again because the agent of a PR Steward run gave
// cause, which says that the check is flaky. The next look asks the forge,
// unless a rule held in code refuses.
func RerunFlaky(watch Watch, check forge.Check, cause runnerv1.CheckCause) Watch {
	watch.Rerun = &Rerun{Check: check.Name, Link: check.Link, Flaky: true, Evidence: cause.Evidence, Paths: slices.Clone(cause.Paths)}
	watch.UnknownSince = time.Time{}
	return watch
}

// askRerun asks the forge to run watch.Rerun again. Nothing that an agent said
// runs a check more than MaxReruns times at one head. And nothing that an agent
// said calls a failure flaky when it is in a test file that the change adds or
// edits.
func askRerun(ctx context.Context, pull forge.Pull, pr forge.PullRequest, watch Watch, now time.Time) (Look, error) {
	rerun := *watch.Rerun
	check := forge.Check{Name: rerun.Check, Link: rerun.Link}
	said := ""
	if rerun.Flaky {
		said = fmt.Sprintf("PR Steward said check %q is flaky (%s), but ", rerun.Check, strings.TrimRight(rerun.Evidence, ". "))
	}
	if watch.Reruns >= MaxReruns {
		return leaveOpen(pr, said+fmt.Sprintf("checks already ran again %d times at this head", watch.Reruns)), nil
	}
	if rerun.Flaky {
		diff, err := pull.Diff(ctx)
		if err != nil {
			if isTransient(ctx, err) {
				return waiting(watch), err
			}
			return leaveOpen(pr, said+"the pull request's diff could not be read: "+err.Error()), nil
		}
		output, err := pull.CheckOutput(ctx, check)
		if err != nil && isTransient(ctx, err) {
			return waiting(watch), err
		}
		// What the check printed only adds files to refuse on, so a check that
		// printed nothing is judged by the diff and the agent's paths.
		if file := failsInChangedTest(diff, output, rerun.Paths); file != "" {
			return leaveOpen(pr, said+fmt.Sprintf("it failed in %s, a test file the change adds or edits", file)), nil
		}
	}
	err := pull.RerunCheck(ctx, check)
	switch {
	case err == nil:
	case errors.Is(err, forge.ErrCannotRerun):
		return leaveOpen(pr, said+fmt.Sprintf("%s cannot run check %q again", pull.Name(), rerun.Check)), nil
	case isTransient(ctx, err):
		return waiting(watch), err
	default:
		return leaveOpen(pr, said+fmt.Sprintf("%s did not run check %q again: %s", pull.Name(), rerun.Check, err.Error())), nil
	}
	rerun.At = now
	watch.Rerun, watch.Since = &rerun, now
	watch.Reruns++
	return Look{Outcome: Waiting, Watch: watch, Log: fmt.Sprintf("ran check %q again (%d of %d at this head)", rerun.Check, watch.Reruns, MaxReruns)}, nil
}

// rerunCancelled asks the forge to run a cancelled check again, before any
// agent is sent to fix it. It reports false when the check is to fail as any
// other would. That is when the head ran checks again MaxReruns times, or when
// the forge cannot or would not run it again.
func rerunCancelled(ctx context.Context, pull forge.Pull, watch Watch, check forge.Check, now time.Time) (Look, bool, error) {
	if watch.Reruns >= MaxReruns {
		return Look{}, false, nil
	}
	if err := pull.RerunCheck(ctx, check); err != nil {
		if !errors.Is(err, forge.ErrCannotRerun) && isTransient(ctx, err) {
			return waiting(watch), true, err
		}
		return Look{}, false, nil
	}
	watch.Rerun = &Rerun{Check: check.Name, Link: check.Link, At: now}
	watch.Reruns++
	watch.Since = now
	return Look{Outcome: Waiting, Watch: watch, Log: fmt.Sprintf("check %q was cancelled; ran it again (%d of %d at this head)", check.Name, watch.Reruns, MaxReruns)}, true, nil
}

// rerunNotStarted reports whether check is still the result the forge was
// asked to replace: the same failed or cancelled run, by its link.
func rerunNotStarted(rerun *Rerun, check forge.Check) bool {
	if rerun == nil || rerun.At.IsZero() || check.Name != rerun.Check || check.Link != rerun.Link {
		return false
	}
	return check.State == forge.CheckFail || check.State == forge.CheckCancelled
}

// failsInChangedTest names a test file that the change adds or edits and that
// the failure is in, or is empty. The file is one the agent named, one the
// check annotated, or one its log names. The log can name it by its path or,
// as Go prints it, by its name and a colon.
func failsInChangedTest(diff string, output forge.CheckOutput, named []string) string {
	for _, file := range parseDiff(diff) {
		changed := file.newPath
		if changed == "" || !isTestFile(changed) {
			continue
		}
		if slices.Contains(named, changed) {
			return changed
		}
		if slices.ContainsFunc(output.Annotations, func(annotation forge.Annotation) bool { return annotation.Path == changed }) {
			return changed
		}
		if strings.Contains(output.Log, changed) || strings.Contains(output.Log, path.Base(changed)+":") {
			return changed
		}
	}
	return ""
}
