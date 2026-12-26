package jobwords

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
)

// FailureOf gives the step at which the last run failed, and what is known about the reason. Both can hold escape
// sequences of an agent, so pass each line through termtext.OneLine, and start no line of the screen with it.
func FailureOf(page *tsunev1.GetJobResponse) (step, why string) {
	if runs := page.GetRuns(); len(runs) > 0 {
		last := runs[len(runs)-1]
		step = cmp.Or(last.GetFailedStep(), last.GetReport().GetFailedStep())
		for _, result := range last.GetSteps() {
			if result.GetName() == step {
				why = result.GetError()
			}
		}
		why = cmp.Or(why, last.GetReport().GetSummary())
	}
	if why != "" {
		return step, why
	}
	for _, entry := range slices.Backward(page.GetHistory()) {
		if entry.GetKind() == tsunev1.HistoryKind_HISTORY_KIND_MESSAGE {
			return step, entry.GetBody()
		}
	}
	return step, ""
}

// WaitReason can hold escape sequences of others, so pass it through termtext.OneLine, and start no line of the screen with it.
func WaitReason(reason *tsunev1.WaitReason) string {
	switch {
	case reason.GetNoRunnerOnline() != nil:
		return "No runner is online. Start a runner, or check that yours can reach the control plane"
	case reason.GetRunnerLacks() != nil:
		lacks := reason.GetRunnerLacks()
		var needs []string
		for _, harness := range lacks.GetHarnesses() {
			needs = append(needs, "the harness "+harness)
		}
		for _, label := range lacks.GetLabels() {
			needs = append(needs, "the label "+label)
		}
		if lacks.GetIsolation() != tsunev1.Isolation_ISOLATION_UNSPECIFIED {
			needs = append(needs, "the isolation "+Enum(lacks.GetIsolation(), "ISOLATION_"))
		}
		return "No online runner has all that it needs: " + strings.Join(needs, ", ")
	case reason.GetProjectCap() != nil:
		capped := reason.GetProjectCap()
		return fmt.Sprintf("%s is at its project cap: its jobs hold %d of %d places", capped.GetRepository(), capped.GetHeld(), capped.GetCap())
	case reason.GetRunnersBusy() != nil:
		return "Each runner that can take it is busy: " + strings.Join(reason.GetRunnersBusy().GetRunners(), ", ")
	case reason.GetRetryBackoff() != nil:
		return "It runs again at " + Time(reason.GetRetryBackoff().GetRetryAt())
	case reason.GetCandidateUnread() != nil:
		return "Tsune could not read the candidate factory of this eval yet"
	case reason.GetUsageLimit() != nil:
		limit := reason.GetUsageLimit()
		return fmt.Sprintf("The usage limit of %s resets at %s", cmp.Or(limit.GetHarness(), "a harness"), Time(limit.GetRetryAt()))
	}
	return "For a reason that this program does not know"
}
