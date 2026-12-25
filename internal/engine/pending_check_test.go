package engine_test

import (
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgejo"
	"github.com/LeonBerner/jidoka/internal/forge/github"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
)

func TestACheckThatStaysPendingEndsTheWatchAndLeavesThePullRequestOpen(t *testing.T) {
	for name, tc := range map[string]struct {
		repo string
		host func(t *testing.T) (forges forge.Forges, open func(branch string))
		want string
	}{
		"GitHub": {"owner/repo", func(t *testing.T) (forge.Forges, func(string)) {
			fake := fakegh.Install(t, "jidoka-bot")
			fake.SetChecks([]map[string]string{{"name": "build", "bucket": "pending", "link": "https://ci.example.test/1"}})
			return forge.Forges{forge.GitHubHost: github.New(nil)}, func(branch string) {
				fake.SetBranchPR(branch, 7, "OPEN", false)
			}
		}, `Left open: check "build" stayed pending for 12 hours: https://ci.example.test/1. https://github.com/owner/repo/pull/7`},
		"Forgejo": {"forgejo.test/owner/app", func(t *testing.T) (forge.Forges, func(string)) {
			server := fakeforgejo.New(t, "token", fakeforgejo.User{Login: "jidoka-bot", Email: "jidoka@forgejo.test"})
			app := server.AddRepo("owner", "app")
			app.Statuses[""] = []fakeforgejo.Status{{Context: "build", State: "pending", TargetURL: "https://ci.example.test/1"}}
			host := forgejo.New(forgejo.Options{Host: "forgejo.test", APIURL: server.APIURL(), Token: "token", Handle: "jidoka-bot"})
			return forge.Forges{"forgejo.test": host}, func(branch string) {
				pull := server.AddPull(app, branch, "main")
				server.Update(func() { pull.HeadSHA = "sha1" })
			}
		}, `Left open: check "build" stayed pending for 12 hours: https://ci.example.test/1. https://forgejo.test/owner/app/pulls/1`},
	} {
		t.Run(name, func(t *testing.T) {
			e := newMergingEngine(t)
			setAutoMerge(e, tc.repo, true)
			setStewardRetries(e, 2)
			now := time.Now()
			e.Store.SetClock(func() time.Time { return now })
			forges, open := tc.host(t)
			setForges(e, forges)
			job := newJob(t, e, jobstore.NewJob{Repo: tc.repo})
			open(job.Branch())
			complete(t, e, assignRun(t, e).RunID, succeed(runnerv1.OutcomeNoChange, "Opened a pull request."))
			gate := assignRun(t, e)
			end(t, e, gate, approved(gate.HeadSHA))

			checkPRs(t, e)
			first := jobOf(t, e, job.ID)
			if watch, waits := watchOf(t, e, job.ID); !waits || len(watch.Pending) != 1 {
				t.Fatalf("job = %+v, want it to wait for the pending check", first)
			}
			now = now.Add(ship.PendingLimit - time.Minute)
			checkPRs(t, e)
			if got := jobOf(t, e, job.ID); got.State != jobs.PRReady || got.Shipping != first.Shipping || !got.UpdatedAt.Equal(first.UpdatedAt) {
				t.Fatalf("job under the limit = %+v, want no change from %+v", got, first)
			}

			now = now.Add(time.Minute)
			checkPRs(t, e)
			got := jobOf(t, e, job.ID)
			if got.State != jobs.PRReady || got.PRState != jobs.PROpen || got.Shipping != "" || got.Retried[jobs.ChecksFailed] != 0 {
				t.Fatalf("job past the limit = %+v", got)
			}
			if message := lastMessage(t, e, job.ID); message != tc.want {
				t.Fatalf("message = %q, want %q", message, tc.want)
			}
			if run := assign(t, e); run != nil {
				t.Fatalf("a run went out for a check that stayed pending: %+v", run)
			}
		})
	}
}
