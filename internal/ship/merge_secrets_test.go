package ship

import (
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/forge"
)

func TestMergeHidesSecretsInWhatTheGateSaid(t *testing.T) {
	const secret = "not-a-known-shape-0123456789"
	const leaked = "ghp_0123456789abcdefABCDEF0123456789abcd"
	directory := control(t, accepted)
	writeGate(t, directory, `{"decision":"human_review","risk":"high","reason":"It adds `+secret+` and `+leaked+`."}`)
	gh := stepForge(forge.PROpen, "")
	if err := Merge(t.Context(), MergeOptions{Control: directory, Handoff: handoffIn(t, directory), Branch: "jidoka/j_1", AutoMerge: true, RequireGate: true, Secrets: []string{secret}, Forge: gh, Repo: testRepo}); err != nil {
		t.Fatal(err)
	}
	request := handedOver(t, directory)
	if request == nil || request.MergeGateReason != "It adds *** and ***." || request.Hold == "" || request.MergeGateDecision != GateHumanReview {
		t.Fatalf("handed over %+v", request)
	}
	if len(gh.PR.Comments) != 1 {
		t.Fatalf("comments = %+v", gh.PR.Comments)
	}
	posted := gh.PR.Comments[0].Body
	if !strings.Contains(posted, "It adds *** and ***.") {
		t.Errorf("no comment gives the masked reason: %s", posted)
	}
	for _, text := range []string{posted, request.Hold, readFile(t, directory, "result.md")} {
		if strings.Contains(text, secret) || strings.Contains(text, leaked) {
			t.Errorf("a secret shows in %q", text)
		}
	}
}
