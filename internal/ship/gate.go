package ship

import (
	"fmt"
	"strings"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

// gateBlocker says why the merge gate stops an automatic merge, or "" when it
// allows one.
func gateBlocker(gate contract.Gate) string {
	if gate.Allows() {
		return ""
	}
	return fmt.Sprintf("merge gate requires human review (%s risk): %s", gate.Risk, gate.Reason)
}

const (
	gateHeadingPrefix       = "### Jidoka Merge Gate — "
	gateHeadingAutoMerge    = gateHeadingPrefix + "Approved for auto-merge"
	gateHeadingApprovedOpen = gateHeadingPrefix + "Approved (left open)"
	gateHeadingHumanReview  = gateHeadingPrefix + "Human review required"
	gateHeadingTripwire     = gateHeadingPrefix + "Human review required (tripwire)"
)

func shortSHA(head string) string {
	if len(head) > 7 {
		return head[:7]
	}
	return head
}

func FormatGateComment(gate contract.Gate, head string, willAutoMerge bool, hold string) string {
	shortHead := shortSHA(head)
	heading := gateHeadingHumanReview
	nextStep := "Left open for human review."
	if gate.Tripwire {
		heading = gateHeadingTripwire
	} else if willAutoMerge {
		heading = gateHeadingAutoMerge
		nextStep = "Will auto-merge automatically once CI checks pass."
	} else if gate.Allows() {
		heading = gateHeadingApprovedOpen
		if hold != "" {
			nextStep = "Left open: " + strings.TrimRight(hold, ". ") + "."
		}
	} else if hold != "" && hold != gateBlocker(gate) {
		nextStep = "Left open: " + strings.TrimRight(hold, ". ") + "."
	}
	riskLabel := map[string]string{
		contract.RiskLow:    "Low",
		contract.RiskMedium: "Medium",
		contract.RiskHigh:   "High",
	}[gate.Risk]
	if riskLabel == "" {
		riskLabel = gate.Risk
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n", heading)
	if shortHead != "" {
		fmt.Fprintf(&b, "- **Commit:** `%s`\n", shortHead)
	}
	fmt.Fprintf(&b, "- **Risk:** %s\n", riskLabel)
	fmt.Fprintf(&b, "- **Judgment:** %s\n", strings.Join(strings.Fields(gate.Reason), " "))
	fmt.Fprintf(&b, "- **Next step:** %s", nextStep)
	return b.String()
}

func gateCommentHeading(body string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(body), "\n")
	return strings.TrimSpace(line)
}

func isGateApprovalHeading(heading string) bool {
	return heading == gateHeadingAutoMerge || heading == gateHeadingApprovedOpen
}

// Once the latest visible merge-gate comment approved the PR with the same
// outcome, further approved runs stop commenting. A change in outcome still
// posts. A duplicate comment for the same commit and outcome is skipped.
func shouldCommentGate(comments []forge.PRComment, nextComment, head string) bool {
	var latestBody, latestHeading string
	for i := len(comments) - 1; i >= 0; i-- {
		if comments[i].Hidden {
			continue
		}
		heading := gateCommentHeading(comments[i].Body)
		if strings.HasPrefix(heading, gateHeadingPrefix) {
			latestBody = postedBody(comments[i].Body)
			latestHeading = heading
			break
		}
	}
	if latestHeading == "" {
		return true
	}
	nextHeading := gateCommentHeading(nextComment)
	if latestHeading != nextHeading {
		return true
	}
	if isGateApprovalHeading(latestHeading) {
		return false
	}
	if short := shortSHA(head); short != "" {
		return !strings.Contains(latestBody, fmt.Sprintf("- **Commit:** `%s`", short))
	}
	return latestBody != postedBody(nextComment)
}

// postedBody is body as a forge keeps it once Jidoka posted it, whatever line
// endings the forge answers with.
func postedBody(body string) string {
	return strings.TrimSpace(forge.Mark(strings.ReplaceAll(strings.TrimSpace(body), "\r\n", "\n")))
}

// color is hex, without #.
func GateLabel(gate contract.Gate, willAutoMerge bool, autoMergeEnabled bool) (name, color, description string) {
	switch {
	case gate.Tripwire:
		return "merge-gate:tripwire", "b60205", "Held by deterministic merge-gate tripwire"
	case willAutoMerge:
		return "merge-gate:auto-merge", "0e8a16", "Approved by merge gate for auto-merge"
	case !autoMergeEnabled && gate.Allows():
		return "merge-gate:observe", "1d76db", "Approved by merge gate in observe mode"
	default:
		return "merge-gate:human-review", "d93f0b", "Held by merge gate for human review"
	}
}

func isGateLabel(name string) bool {
	switch name {
	case "merge-gate:auto-merge", "merge-gate:human-review", "merge-gate:tripwire", "merge-gate:observe":
		return true
	default:
		return false
	}
}
