package controlplane

import (
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/identity"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// A saved automation starts jobs on its schedule only while the person who
// saved it may start jobs.
func TestASavedAutomationPausesWhileItsCreatorCannotStartJobs(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	if err := f.server.factoryStore.AddProject(ctx, "owner/repo", "boss"); err != nil {
		t.Fatal(err)
	}
	boss, err := f.identity.ResolveGitHubLogin(ctx, identity.GitHubProfile{ID: "1", Login: "boss"}, "github-id:1", "")
	if err != nil {
		t.Fatal(err)
	}
	invite, _, err := f.identity.CreateInvite(ctx, identity.UserRoleMember, identity.GitHubAccount{ID: "2", Login: "alice"}, "", boss.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	alice, err := f.identity.ResolveGitHubLogin(ctx, identity.GitHubProfile{ID: "2", Login: "alice"}, "github-id:1", invite.ID)
	if err != nil {
		t.Fatal(err)
	}
	token, err := f.identity.CreateScopedToken(ctx, "alice-laptop", identity.RoleOperator, identity.ScopeRun, identity.Maker{UserID: alice.User.ID})
	if err != nil {
		t.Fatal(err)
	}
	spec := automationSpec("Review the open pull requests.")
	spec.Schedule = "0 9 * * *"
	if _, err := f.automationClient().CreateAutomation(ctx, withToken(connect.NewRequest(&jidokav1.CreateAutomationRequest{Name: "nightly", Spec: spec}), token)); err != nil {
		t.Fatal(err)
	}
	// due makes an occurrence due, as if the schedule last looked two days
	// ago, and has the schedule look.
	due := func() {
		t.Helper()
		if err := f.store.SetCursor(ctx, "schedule", "nightly", time.Now().Add(-48*time.Hour)); err != nil {
			t.Fatal(err)
		}
		if err := f.server.schedule.Poll(ctx); err != nil {
			t.Fatal(err)
		}
	}
	started := func() int {
		t.Helper()
		jobs, err := f.store.ListJobs(ctx, jobstore.JobFilter{})
		if err != nil {
			t.Fatal(err)
		}
		return len(jobs)
	}

	disabled := true
	if _, err := f.identity.UpdateUser(ctx, alice.User.ID, nil, &disabled); err != nil {
		t.Fatal(err)
	}
	due()
	if n := started(); n != 0 {
		t.Fatalf("the automation of a disabled member started %d jobs, want none", n)
	}
}
