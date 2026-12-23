package controlplane

import (
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func TestTheHoldIsWhatJidokaSaidLast(t *testing.T) {
	held := jobstore.Job{Job: jobs.Job{State: jobs.PRReady, PRNumber: 7}}
	entries := []jobstore.Entry{
		{Kind: jobstore.EntryReport, Body: "pr_ready: Left open: auto-merge is off. https://forge.test/pr/7"},
		{Kind: jobstore.EntryComment, Body: "Looks fine to me."},
	}
	if got := holdOf(held, entries); got != "Left open: auto-merge is off. https://forge.test/pr/7" {
		t.Fatalf("hold = %q, want the run's report without its outcome", got)
	}
	looked := append(slices.Clone(entries), jobstore.Entry{Kind: jobstore.EntryMessage, Body: "Left open: Tripwire: modifies CI workflow .github/workflows/ci.yml. https://forge.test/pr/7"})
	if got := holdOf(held, looked); !strings.HasPrefix(got, "Left open: Tripwire:") {
		t.Fatalf("hold = %q, want the look's message", got)
	}
	waiting := held
	waiting.Shipping = `{"head":"abc"}`
	if got := holdOf(waiting, looked); got != "" {
		t.Fatalf("hold = %q for a pull request that waits for its checks", got)
	}
}

func TestAPullRequestSaysWhoMergedIt(t *testing.T) {
	members := memberNames([]identity.User{
		{ID: "u-ana", Accounts: []identity.ForgeAccount{{Host: identity.GitHubHost, ID: "1", Login: "ana"}}, Email: "ana@example.com"},
		{ID: "u-bo", Email: "bo@example.com"},
	})
	for _, test := range []struct {
		job  jobs.Job
		want string
	}{
		{jobs.Job{MergedBy: jobs.MergedByJidoka}, "jidoka"},
		{jobs.Job{MergedBy: jobs.MergedByPerson, MergedByUser: "u-ana"}, "ana"},
		{jobs.Job{MergedBy: jobs.MergedByPerson, MergedByUser: "u-bo"}, "bo@example.com"},
		{jobs.Job{MergedBy: jobs.MergedByPerson}, ""},
		{jobs.Job{}, ""},
	} {
		if got := mergedBy(test.job, members); got != test.want {
			t.Errorf("mergedBy(%q, %q) = %q, want %q", test.job.MergedBy, test.job.MergedByUser, got, test.want)
		}
	}
}
