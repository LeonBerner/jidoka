package controlplane

import (
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func (f *fixture) findJobs(t *testing.T, repo string, commits ...string) (*jidokav1.FindJobsByCommitResponse, error) {
	t.Helper()
	response, err := f.jobClient().FindJobsByCommit(t.Context(), withToken(connect.NewRequest(&jidokav1.FindJobsByCommitRequest{Repository: repo, Commits: commits}), f.token))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

func TestFindJobsByCommitNamesTheJobAndWhyItRan(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	f.server.engine.PublicURL = "https://jidoka.example.com"
	request := promptJob("find")
	request.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: strings.Repeat("Retry the upload. ", 400)}
	created, err := f.createJob(t, f.token, request)
	if err != nil {
		t.Fatal(err)
	}
	id, cost := created.Job.Id, 1.25
	advance(t, f.server.engine, id)
	run := f.mustNextRun(t, f.token, stepsHello)
	builder := runnerv1.Agent{Name: "builder", Harness: "claude", Model: "opus"}
	f.mustComplete(t, f.token, run.RunID, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done."},
		Cost:   &cost,
		Route:  &runnerv1.Route{Playbook: "bugfix", PlaybookTitle: "Fix a bug", Reason: "The upload fails."},
		Stages: []runnerv1.StageResult{
			{Name: "build", State: string(runs.Succeeded), Agents: []runnerv1.Agent{builder, {Name: "reviewer", Harness: "codex"}}},
			{Name: "fix", State: string(runs.Succeeded), Agents: []runnerv1.Agent{builder}},
		},
	})
	merged := time.Now()
	for _, state := range []jobs.Event{jobs.RunAgain{}, jobstest.RunEnd{State: jobs.Done, PRNumber: 7, MergedAt: &merged}.Ended()} {
		if _, _, err := f.store.Apply(t.Context(), id, state); err != nil {
			t.Fatal(err)
		}
	}
	mine, byHand, pushed, unknown := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40), strings.Repeat("d", 40)
	f.github.SetCommitPRs(mine, fakegh.CommitPR{Repo: "owner/repo", Number: 7, Merged: true}, fakegh.CommitPR{Repo: "upstream/repo", Number: 8, Merged: true})
	f.github.SetCommitPRs(byHand, fakegh.CommitPR{Repo: "owner/repo", Number: 6, Merged: true})
	f.github.SetCommitPRs(pushed)

	found, err := f.findJobs(t, "Owner/Repo", pushed, mine, byHand, unknown, mine)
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
	if job.Job.Id != id || job.Job.CreatedBy == "" || job.Url != "https://jidoka.example.com/#/jobs/"+id || job.GetCostUsd() != cost || job.Route.GetPlaybook() != "bugfix" {
		t.Errorf("job = %v", job)
	}
	if len(job.Request) != maxFoundRequestSize || !strings.HasPrefix(job.Request, "Retry the upload. ") {
		t.Errorf("request has %d bytes, want it cut to %d", len(job.Request), maxFoundRequestSize)
	}
	if len(job.Agents) != 2 || job.Agents[0].Model != "opus" || job.Agents[1].Harness != "codex" {
		t.Errorf("agents = %v, want the builder and the reviewer once each", job.Agents)
	}
}

func (f *fixture) mergedJob(t *testing.T) string {
	t.Helper()
	job, merged := f.assign(t, "merged"), time.Now()
	f.finishWithChange(t, job.ID, strings.Repeat("f", 40))
	if _, _, err := f.store.Apply(t.Context(), job.ID, jobs.RunAgain{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.Apply(t.Context(), job.ID, jobstest.RunEnd{State: jobs.Done, PRNumber: 7, MergedAt: &merged}.Ended()); err != nil {
		t.Fatal(err)
	}
	return job.ID
}

func TestFindJobsByCommitRefusesWhatItCannotAnswer(t *testing.T) {
	f := newFixture(t)
	commit := strings.Repeat("a", 40)
	f.mergedJob(t)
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
		if _, err := f.findJobs(t, test.repo, test.commits...); connect.CodeOf(err) != test.code {
			t.Errorf("%s: err = %v, want %v", name, err, test.code)
		}
	}
	f.github.Fail("gh: Bad Gateway (HTTP 502)")
	if _, err := f.findJobs(t, "owner/repo", commit); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("while the forge fails: err = %v, want unavailable, and never no job", err)
	}
}
