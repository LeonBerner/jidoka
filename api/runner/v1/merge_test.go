package runnerv1

import "testing"

func TestOnlyAnExactApprovalAtLowRiskAllowsAMerge(t *testing.T) {
	for _, decision := range []string{"", "approve", "human_review", "Approve", " approve", "approved"} {
		for _, risk := range []string{"", "low", "medium", "high", "LOW", "low ", "lowest"} {
			want := decision == "approve" && risk == "low"
			if got := MergeGateAllows(decision, risk); got != want {
				t.Errorf("MergeGateAllows(%q, %q) = %v, want %v", decision, risk, got, want)
			}
		}
	}
}
