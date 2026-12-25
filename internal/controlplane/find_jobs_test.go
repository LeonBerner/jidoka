package controlplane_test

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/runs"
)

const foundRequestSize = 4096

func jobsBehind(t *testing.T, p *planetest.Plane, repository string, commits ...string) (*jidokav1.FindJobsByCommitResponse, error) {
	t.Helper()
	return planetest.Call(t, p.Operator.Jobs.FindJobsByCommit, &jidokav1.FindJobsByCommitRequest{Repository: repository, Commits: commits})
}

func TestFindJobsByCommitNamesTheJobAndWhyItRan(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Config: func(settings *config.Config) {
		settings.Server.PublicURL, settings.Auth.AllowTokenOnlyPublic = "https://jidoka.example.com", true
	}})
	request := planetest.NewJob("find")
	request.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: strings.Repeat("Retry the upload. ", 400)}
	id, cost := p.StartJob(t, request).Id, 1.25
	p.GitHub.SetBranchPR("jidoka/"+id, 7, "MERGED", false)
	runner := p.NewRunner(t, "runner-1")
	builder := runnerv1.Agent{Name: "builder", ReportedOptions: runnerv1.ReportedOptions{Harness: "claude", Model: "opus"}}
	runner.Complete(t, runner.Next(t).RunID, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomePRReady, Summary: "Opened PR #7."},
		Cost:   &cost,
		Route:  &runnerv1.Route{Playbook: "bugfix", PlaybookTitle: "Fix a bug", Reason: "The upload fails."},
		Stages: []runnerv1.StageResult{
			{Name: "build", State: string(runs.Succeeded), Agents: []runnerv1.Agent{builder, {Name: "reviewer", ReportedOptions: runnerv1.ReportedOptions{Harness: "codex"}}}},
			{Name: "fix", State: string(runs.Succeeded), Agents: []runnerv1.Agent{builder}},
		},
	})
	p.WaitForState(t, id, jidokav1.JobState_JOB_STATE_DONE)
	mine, byHand, pushed, unknown := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40), strings.Repeat("d", 40)
	p.GitHub.SetCommitPRs(mine, fakegh.CommitPR{Repo: "owner/repo", Number: 7, Merged: true}, fakegh.CommitPR{Repo: "upstream/repo", Number: 8, Merged: true})
	p.GitHub.SetCommitPRs(byHand, fakegh.CommitPR{Repo: "owner/repo", Number: 6, Merged: true})
	p.GitHub.SetCommitPRs(pushed)

	found, err := jobsBehind(t, p, "Owner/Repo", pushed, mine, byHand, unknown, mine)
	if err != nil {
		t.Fatal(err)
	}
	var commits []string
	for _, commit := range found.Commits {
		commits = append(commits, commit.Commit)
		if commit.Commit != mine && len(commit.PullRequests) != 0 {
			t.Errorf("%s = %v, want no job", commit.Commit, commit.PullRequests)
		}
	}
	if !slices.Equal(commits, []string{pushed, mine, byHand, unknown}) {
		t.Fatalf("commits = %v, want each one once, in the order of the request", commits)
	}
	if prs := found.Commits[1].PullRequests; len(prs) != 1 || prs[0].JobId != id || prs[0].Number != 7 || prs[0].Url != "https://github.com/owner/repo/pull/7" {
		t.Fatalf("pull requests = %v, want #7 of %s", prs, id)
	}
	if len(found.Jobs) != 1 {
		t.Fatalf("jobs = %v, want %s once", found.Jobs, id)
	}
	job := found.Jobs[0]
	if job.Job.Id != id || job.Job.CreatedBy != planetest.OperatorName || job.Url != "https://jidoka.example.com/#/jobs/"+id || job.GetCostUsd() != cost || job.Route.GetPlaybook() != "bugfix" {
		t.Errorf("job = %v", job)
	}
	if len(job.Request) != foundRequestSize || !strings.HasPrefix(job.Request, "Retry the upload. ") {
		t.Errorf("request has %d bytes, want it cut to %d", len(job.Request), foundRequestSize)
	}
	if len(job.Agents) != 2 || job.Agents[0].Options.GetModel() != "opus" || job.Agents[1].Options.GetHarness() != "codex" {
		t.Errorf("agents = %v, want the builder and the reviewer once each", job.Agents)
	}
}

func TestFindJobsByCommitRefusesWhatItCannotAnswer(t *testing.T) {
	at := newPlace(t, planetest.Repository)
	commit := strings.Repeat("a", 40)
	at.changed(t, true)
	for name, test := range map[string]struct {
		repo    string
		commits []string
		code    connect.Code
	}{
		"no repository":            {"", []string{commit}, connect.CodeInvalidArgument},
		"no commit":                {"owner/repo", nil, connect.CodeInvalidArgument},
		"a short commit":           {"owner/repo", []string{"abc1234"}, connect.CodeInvalidArgument},
		"too many commits":         {"owner/repo", slices.Repeat([]string{commit}, 101), connect.CodeInvalidArgument},
		"a repository with no job": {"owner/other", []string{commit}, connect.CodeNotFound},
	} {
		if _, err := jobsBehind(t, at.Plane, test.repo, test.commits...); connect.CodeOf(err) != test.code {
			t.Errorf("%s: err = %v, want %v", name, err, test.code)
		}
	}
	at.GitHub.Fail("gh: Bad Gateway (HTTP 502)")
	if _, err := jobsBehind(t, at.Plane, "owner/repo", commit); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("while the forge fails: err = %v, want unavailable, and never no job", err)
	}
}
