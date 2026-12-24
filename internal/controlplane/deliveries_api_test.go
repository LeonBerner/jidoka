package controlplane_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
)

func TestGetJobShowsWhatItCouldNotSendAndLeavesOutWhatArrived(t *testing.T) {
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	defer webhook.Close()
	p := planetest.Start(t, planetest.Options{Config: func(settings *config.Config) { settings.Notify.Webhook = webhook.URL }})
	p.GitHub.SetIssue(9, "Broken login", "Login fails")
	job := p.StartJob(t, issueJob("issue-9", 9))
	for deadline := time.Now().Add(soon); len(p.GitHub.Posted()) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the job did not greet its issue")
		}
	}
	p.GitHub.FailOn("comment", "gh: Not Found (HTTP 404)")
	runner := p.NewRunner(t, "runner-1")
	runner.Complete(t, runner.Next(t).RunID, broken)

	var unsent []*jidokav1.Delivery
	for deadline := time.Now().Add(soon); ; time.Sleep(5 * time.Millisecond) {
		unsent = p.Job(t, job.Id).Deliveries
		if len(unsent) == 2 && unsent[0].Attempts > 0 && unsent[1].Attempts > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("deliveries = %v, want the retried webhook and the refused message", unsent)
		}
	}
	retried, dropped := unsent[0], unsent[1]
	if retried.Kind != "webhook" {
		retried, dropped = dropped, retried
	}
	if retried.Kind != "webhook" || !strings.Contains(retried.LastError, "502") || retried.GivenUp || !retried.NextAttemptAt.AsTime().After(retried.CreatedAt.AsTime()) {
		t.Fatalf("retried = %v", retried)
	}
	if dropped.Kind != "message" || !strings.Contains(dropped.LastError, "404") || !dropped.GivenUp || dropped.NextAttemptAt != nil {
		t.Fatalf("dropped = %v", dropped)
	}
}

func TestGetJobHasNoDeliveriesForAJobThatSendsNothing(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	if got := p.Job(t, p.StartJob(t, planetest.NewJob("no-outbox")).Id).Deliveries; len(got) != 0 {
		t.Fatalf("deliveries = %v", got)
	}
}
