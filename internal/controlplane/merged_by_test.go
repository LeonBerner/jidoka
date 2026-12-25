package controlplane

import (
	"testing"

	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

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
