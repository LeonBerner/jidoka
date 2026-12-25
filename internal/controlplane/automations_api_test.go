package controlplane_test

import (
	"testing"
	"time"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/identity"
)

func automationNamed(t *testing.T, p *planetest.Plane, name string) *jidokav1.Automation {
	t.Helper()
	for _, automation := range automationsOf(t, p) {
		if automation.Name == name {
			return automation
		}
	}
	t.Fatalf("no automation is named %s", name)
	return nil
}

func startsAJobOnce(t *testing.T, p *planetest.Plane, name string, isDue func()) *jidokav1.Job {
	t.Helper()
	before := automationNamed(t, p, name).LastJob.GetJob().GetId()
	isDue()
	for deadline := time.Now().Add(soon); ; time.Sleep(5 * time.Millisecond) {
		if last := automationNamed(t, p, name).LastJob.GetJob(); last.GetId() != before {
			return last
		}
		if time.Now().After(deadline) {
			t.Fatalf("the schedule did not start %s", name)
		}
	}
}

func TestASavedAutomationPausesWhileItsCreatorCannotStartJobs(t *testing.T) {
	clock := planetest.NewClock(time.Now().UTC())
	p := planetest.Start(t, planetest.Options{Clock: clock, Intervals: controlplane.Intervals{Sources: 10 * time.Millisecond}})
	dev := p.NewTeam(t).Member
	p.GitHub.SetPermission(2, "write")
	spec := onDefault("Review the open pull requests.")
	spec.Schedule, spec.Timezone = "0 9 * * *", "UTC"
	planetest.Must(t, p.TokenOf(t, dev, identity.ScopeRun).Automations.CreateAutomation, &jidokav1.CreateAutomationRequest{Name: "nightly", Spec: spec})
	if _, err := createAutomation(t, p, "sweep", spec); err != nil {
		t.Fatal(err)
	}
	if got := automationNamed(t, p, "nightly"); got.CreatedBy != "dev" || got.Paused || got.NextDue == nil {
		t.Fatalf("automation = %v, want dev's, due and not paused", got)
	}
	for _, name := range []string{"nightly", "sweep"} {
		if err := p.Stores.Jobs.SetCursor(t.Context(), "schedule", name, clock.Now()); err != nil {
			t.Fatal(err)
		}
	}
	staysOff := func(who string) {
		t.Helper()
		for range 2 {
			started := startsAJobOnce(t, p, "sweep", func() { clock.Advance(25 * time.Hour) })
			if _, err := cancel(t, p, started.Id); err != nil {
				t.Fatal(err)
			}
		}
		if got := automationNamed(t, p, "nightly"); got.LastJob != nil || got.CreatedBy != "dev" || !got.Paused || got.NextDue != nil || got.Spec.Schedule != "0 9 * * *" {
			t.Fatalf("automation of %s = %v, want no job, and it paused with its schedule and no next due", who, got)
		}
		for _, record := range p.Log.AuditRecords() {
			if record.Outcome == "denied" {
				t.Fatalf("the schedule tried to start the automation of %s: %+v", who, record)
			}
		}
	}
	update := func(request *jidokav1.UpdateMemberRequest) {
		t.Helper()
		planetest.Must(t, p.Operator.Team.UpdateMember, request)
	}

	update(turned(dev.User.ID, true))
	staysOff("a disabled member")
	update(withRole(dev.User.ID, jidokav1.UserRole_USER_ROLE_VIEWER))
	update(turned(dev.User.ID, false))
	staysOff("a viewer")

	started := startsAJobOnce(t, p, "nightly", func() { update(withRole(dev.User.ID, jidokav1.UserRole_USER_ROLE_MEMBER)) })
	if automationNamed(t, p, "nightly").Paused {
		t.Fatal("the automation is still paused once dev may start jobs")
	}

	if _, err := cancel(t, p, started.Id); err != nil {
		t.Fatal(err)
	}
	update(turned(dev.User.ID, true))
	ran, err := runAutomation(t, p, &jidokav1.RunAutomationRequest{Name: "nightly"})
	if err != nil || !ran.Created {
		t.Fatalf("run by hand: %v, %v", ran, err)
	}
}

func TestAnAutomationSavedOnTheHostActsForNoOne(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	spec := onDefault("Sweep.")
	spec.Schedule, spec.Timezone = "0 9 * * *", "UTC"
	created, err := createAutomation(t, p, "sweep", spec)
	if err != nil {
		t.Fatal(err)
	}
	if created.CreatedBy != "" || created.Paused || created.NextDue == nil {
		t.Fatalf("automation = %v, want no one's, due and not paused", created)
	}
}
