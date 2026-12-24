package controlplane_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func TestWhoseCommentsCount(t *testing.T) {
	var mu sync.Mutex
	asked, down := map[string]bool{}, errors.New("bad gateway")
	host := forgetest.New()
	host.PermissionFunc = func(_ context.Context, _ forge.RepoRef, account forge.Account) (forge.Permission, error) {
		mu.Lock()
		defer mu.Unlock()
		asked[account.ID] = true
		if account.ID == "4" {
			return forge.PermissionRead, down
		}
		return forge.PermissionWrite, down
	}
	host.IdentityFunc = func(context.Context) (forge.Identity, error) { return forge.Identity{Name: "jidoka-app[bot]"}, nil }
	p := planetest.Start(t, planetest.Options{
		Forges:    host.Forges(),
		Intervals: controlplane.Intervals{PullRequests: 10 * time.Millisecond},
		Config:    func(settings *config.Config) { settings.GitHub.ReviewBots = []string{"Lint[bot]", "jidoka-app[bot]"} },
	})
	boss := p.NewTeam(t).Admin
	invite, _, err := p.Stores.Identity.CreateInvite(t.Context(), identity.UserRoleMember, identity.GitHubAccount{ID: "4", Login: "reader"}, "", boss.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Stores.Identity.ResolveGitHubLogin(t.Context(), identity.GitHubProfile{ID: "4", Login: "reader"}, "github-id:1", invite.ID); err != nil {
		t.Fatal(err)
	}

	job := p.StartJob(t, planetest.NewJob("reviewed"))
	var comments []forge.ReviewComment
	says := func(account forge.Account, body string, at time.Time) {
		comments = append(comments, forge.ReviewComment{ID: forge.CommentID(forge.CommentDiff, int64(len(comments)+1)), Account: account, Kind: forge.CommentDiff, Review: forge.ReviewCommented, Path: "main.go", Line: 3, Body: body, At: at, PostedAt: at})
	}
	show := func() {
		host.SetReviewComments(planetest.Repository, 7, comments...)
		host.SetPR(planetest.Repository, "jidoka/"+job.Id, &forge.PR{Number: 7, UpdatedAt: time.Now()})
	}
	first := time.Now().Add(-time.Hour)
	for _, each := range []struct {
		body    string
		account forge.Account
	}{
		{"counts: a member who may write", forge.Account{ID: "2", Login: "dev"}},
		{"counts: a member under a new login", forge.Account{ID: "2", Login: "dev-new"}},
		{"ignored: someone else under a member's login", forge.Account{ID: "99", Login: "dev"}},
		{"counts: an admin, whom no forge is asked about", forge.Account{ID: "1", Login: "boss"}},
		{"ignored: a viewer", forge.Account{ID: "3", Login: "obs"}},
		{"ignored: a member who may only read the repository", forge.Account{ID: "4", Login: "reader"}},
		{"ignored: an account that is gone", forge.Account{}},
		{"counts: an allowed bot", forge.Account{ID: "7", Login: "lint[bot]", Bot: true}},
		{"ignored: any other bot", forge.Account{ID: "2", Login: "other[bot]", Bot: true}},
		{"ignored: Jidoka's own handle", forge.Account{ID: "2", Login: planetest.Handle}},
		{"ignored: Jidoka's own app, though listed", forge.Account{ID: "8", Login: "jidoka-app[bot]", Bot: true}},
	} {
		says(each.account, each.body, first)
	}
	host.SetPull(planetest.Repository, &forgetest.Pull{PR: forge.PullRequest{Number: 7, HeadSHA: "abc123", State: forge.PROpen, MergeState: forge.MergeReady}})
	show()

	runner := p.NewRunner(t, "runner-1")
	opened := runnerv1.Completion{State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: runnerv1.OutcomePRReady, Summary: "Opened PR #7"}}
	runner.Complete(t, runner.Next(t).RunID, opened)
	p.WaitForState(t, job.Id, jidokav1.JobState_JOB_STATE_PR_READY)
	for deadline := time.Now().Add(soon); !strings.Contains(p.Log.String(), "bad gateway"); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("log = %s, want the failure of the forge", p.Log)
		}
	}
	if page := p.Job(t, job.Id); page.Job.State != jidokav1.JobState_JOB_STATE_PR_READY || len(page.Runs) != 1 {
		t.Fatalf("while the forge is down: job = %v", page)
	}

	mu.Lock()
	down = nil
	clear(asked)
	mu.Unlock()
	fix := runner.Next(t)
	for _, comment := range comments {
		if told := strings.Contains(fix.Prompt, comment.Body); told != strings.HasPrefix(comment.Body, "counts") {
			t.Errorf("%s: the run was told of it = %v", comment.Body, told)
		}
	}
	mu.Lock()
	if ids := slices.Sorted(maps.Keys(asked)); !slices.Equal(ids, []string{"2", "4"}) {
		t.Errorf("Jidoka asked the forge about %v, want only the members 2 and 4", ids)
	}
	mu.Unlock()
	for _, record := range p.Log.AuditRecords() {
		if record.Outcome == "denied" {
			t.Errorf("the audit log has %+v for a comment that asked for nothing", record)
		}
	}

	runner.Complete(t, fix.RunID, opened)
	p.WaitForState(t, job.Id, jidokav1.JobState_JOB_STATE_PR_READY)
	p.Log.Forget()
	for _, account := range []forge.Account{{ID: "4", Login: "reader"}, {ID: "99", Login: "dev"}, {ID: "2", Login: "dev"}} {
		says(account, "/jidoka stop", first.Add(time.Duration(len(comments))*time.Minute))
	}
	show()
	p.WaitForState(t, job.Id, jidokav1.JobState_JOB_STATE_CANCELLED)
	var refused []string
	for _, record := range p.Log.AuditRecords() {
		if record.Outcome == "denied" {
			refused = append(refused, record.ActorName+" "+record.Target)
		}
	}
	if want := []string{"reader " + job.Id, "account 99 on github.com " + job.Id}; !slices.Equal(refused, want) {
		t.Errorf("the audit log has %q for refused commands, want %q", refused, want)
	}
}
