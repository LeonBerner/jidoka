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
	f.github.SetAccount(2, "alice")
	f.github.SetPermission(2, "write")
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

	listed := func() *jidokav1.Automation {
		t.Helper()
		automations := f.automations(t)
		if len(automations) != 1 {
			t.Fatalf("automations = %v", automations)
		}
		return automations[0]
	}
	if got := listed(); got.CreatedBy != "alice" || got.Paused || got.NextDue == nil {
		t.Fatalf("automation = %v, want alice's, due and not paused", got)
	}

	setUser := func(role string, disabled bool) {
		t.Helper()
		if _, err := f.identity.UpdateUser(ctx, alice.User.ID, &role, &disabled); err != nil {
			t.Fatal(err)
		}
	}
	setUser(identity.UserRoleMember, true)
	due()
	if n := started(); n != 0 {
		t.Fatalf("the automation of a disabled member started %d jobs, want none", n)
	}
	if got := listed(); got.CreatedBy != "alice" || !got.Paused || got.NextDue != nil || got.Spec.Schedule != "0 9 * * *" {
		t.Fatalf("automation = %v, want it paused with its schedule and no next due", got)
	}
	setUser(identity.UserRoleViewer, false)
	due()
	if n := started(); n != 0 || !listed().Paused {
		t.Fatalf("the automation of a viewer started %d jobs, want none and paused", n)
	}

	setUser(identity.UserRoleMember, false)
	due()
	if n := started(); n != 1 || listed().Paused {
		t.Fatalf("jobs = %d, want the schedule to start one again once alice may", n)
	}

	// Someone who may start jobs can still run a paused automation by hand.
	if _, err := f.store.Cancel(ctx, listed().LastJob.Job.Id, "test"); err != nil {
		t.Fatal(err)
	}
	setUser(identity.UserRoleMember, true)
	ran, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "nightly"})
	if err != nil || !ran.Created {
		t.Fatalf("run by hand: %v, %v", ran, err)
	}
}

// An automation saved with a token made on the host acts for no one, so no
// person's account pauses it.
func TestAnAutomationSavedOnTheHostActsForNoOne(t *testing.T) {
	f := newFixture(t)
	if err := f.server.factoryStore.AddProject(t.Context(), "owner/repo", "boss"); err != nil {
		t.Fatal(err)
	}
	spec := automationSpec("Sweep.")
	spec.Schedule = "0 9 * * *"
	created, err := f.createAutomation(t, "sweep", spec)
	if err != nil {
		t.Fatal(err)
	}
	if created.CreatedBy != "" || created.Paused || created.NextDue == nil {
		t.Fatalf("automation = %v, want no one's, due and not paused", created)
	}
}
