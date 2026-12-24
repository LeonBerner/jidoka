package controlplane_test

import (
	"fmt"
	"strings"
	"testing"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
)

func startOnIssue(t *testing.T, p *planetest.Plane, repository string, number int32) error {
	t.Helper()
	request := planetest.NewJob(fmt.Sprintf("issue-%d", number))
	request.Repository, request.Work = repository, &jidokav1.CreateJobRequest_IssueNumber{IssueNumber: number}
	_, err := planetest.Call(t, p.Operator.Jobs.CreateJob, request)
	return err
}

func TestAForgeCallIsTimedByTheForgesKindTheOperationAndTheOutcome(t *testing.T) {
	p := planetest.Start(t, measured())
	p.GitHub.SetIssue(7, "Title", "Body")
	if err := startOnIssue(t, p, planetest.Repository, 7); err != nil {
		t.Fatal(err)
	}
	p.GitHub.FailOn("issues/8", "gh: Bad Gateway (HTTP 502)")
	if err := startOnIssue(t, p, planetest.Repository, 8); err == nil {
		t.Fatal("the failed call succeeded")
	}
	scrapes(t, p,
		`jidoka_forge_call_seconds_count{service="github",operation="issue",outcome="ok"} 1`,
		`jidoka_forge_call_seconds_count{service="github",operation="issue",outcome="transient"} 1`,
	)
	if body := scraped(t, p); strings.Contains(body, "owner") || strings.Contains(body, "github.com") {
		t.Errorf("a forge call's labels name the repository or the host:\n%s", body)
	}
}

func TestAForgeIsNamedByItsKindAndNeverItsHost(t *testing.T) {
	forgejo := newForgejo(t)
	options := measured()
	options.Config = func(settings *config.Config) {
		withMetrics("")(settings)
		onForgejo(forgejo)(settings)
	}
	p := planetest.Start(t, options)
	if err := startOnIssue(t, p, forgejoHost+"/owner/app", 3); err == nil {
		t.Fatal("a missing issue was found")
	}
	scrapes(t, p, `jidoka_forge_call_seconds_count{service="forgejo",operation="issue",outcome="not_found"} 1`)
	if body := scraped(t, p); strings.Contains(body, forgejoHost) || strings.Contains(body, "owner") {
		t.Errorf("a forge call's labels name the host or the repository:\n%s", body)
	}
}
