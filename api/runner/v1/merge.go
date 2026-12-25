package runnerv1

const (
	MergeGateApprove = "approve"
	MergeGateLowRisk = "low"
)

// MergeGateAllows reports whether a merge gate's verdict lets Jidoka merge without a person. Only
// these exact words do, so a verdict in any other spelling holds the pull request.
func MergeGateAllows(decision, risk string) bool {
	return decision == MergeGateApprove && risk == MergeGateLowRisk
}
