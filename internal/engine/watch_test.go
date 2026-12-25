package engine_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func TestTheHoldIsWhatJidokaSaidLast(t *testing.T) {
	held := jobstore.Job{Job: jobs.Job{State: jobs.PRReady, PRNumber: 7}}
	entries := []jobstore.Entry{
		{Kind: jobstore.EntryReport, Body: "pr_ready: Left open: auto-merge is off. https://forge.test/pr/7"},
		{Kind: jobstore.EntryComment, Body: "Looks fine to me."},
	}
	if got := engine.HoldOf(held, entries); got != "Left open: auto-merge is off. https://forge.test/pr/7" {
		t.Fatalf("hold = %q, want the run's report without its outcome", got)
	}
	looked := append(slices.Clone(entries), jobstore.Entry{Kind: jobstore.EntryMessage, Body: "Left open: Tripwire: modifies CI workflow .github/workflows/ci.yml. https://forge.test/pr/7"})
	if got := engine.HoldOf(held, looked); !strings.HasPrefix(got, "Left open: Tripwire:") {
		t.Fatalf("hold = %q, want the look's message", got)
	}
	waiting := held
	waiting.Shipping = `{"head":"abc"}`
	if got := engine.HoldOf(waiting, looked); got != "" {
		t.Fatalf("hold = %q for a pull request that waits for its checks", got)
	}
}
