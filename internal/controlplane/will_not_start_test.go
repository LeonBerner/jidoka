package controlplane

import (
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func TestWhyALaterJobWillNotStart(t *testing.T) {
	merged, now := time.Now(), time.Now()
	for name, test := range map[string]struct {
		child jobstore.Job
		when  string
		owes  bool
		want  string
	}{
		"waits for a merge":        {child: jobstore.Job{Job: jobs.Job{State: jobs.PRReady, PRNumber: 3, PRState: jobs.PROpen}}, when: "on_merge"},
		"waits for a pull request": {child: jobstore.Job{Job: jobs.Job{State: jobs.Working}}, when: "on_pr"},
		"starting":                 {child: jobstore.Job{Job: jobs.Job{State: jobs.Done, PRNumber: 3, MergedAt: &merged}}, when: "on_merge", owes: true},
		"refused at the merge":     {child: jobstore.Job{Job: jobs.Job{State: jobs.Done, PRNumber: 3, MergedAt: &merged}}, when: "on_merge", want: "Jidoka did not start it when the pull request merged: its repository or pipeline is no longer allowed"},
		"refused at the opening":   {child: jobstore.Job{Job: jobs.Job{State: jobs.PRReady, PRNumber: 3, PROpenedAt: &now}}, when: "on_pr", want: "Jidoka did not start it when the pull request opened: its repository or pipeline is no longer allowed"},
		"a closed pull request":    {child: jobstore.Job{Job: jobs.Job{State: jobs.Done, PRNumber: 3, PRState: jobs.PRClosed}}, when: "on_merge", want: "The pull request before it closed without merging"},
		"a failed job with no PR":  {child: jobstore.Job{Job: jobs.Job{State: jobs.Failed}}, when: "on_merge", want: "The job before it ended without a pull request"},
		"a failed job with a PR":   {child: jobstore.Job{Job: jobs.Job{State: jobs.Failed, PRNumber: 3, PRState: jobs.PROpen}}, when: "on_merge"},
		"a cancelled job":          {child: jobstore.Job{Job: jobs.Job{State: jobs.Cancelled, PRNumber: 3, PRState: jobs.PROpen}}, when: "on_merge", want: "The job before it was cancelled"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := willNotStart(test.child, test.when, test.owes); got != test.want {
				t.Fatalf("willNotStart = %q, want %q", got, test.want)
			}
		})
	}
}
