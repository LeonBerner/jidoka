package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// When a pull request merges on the forge, the commits people added after the
// merge gate's verdict say whether they merged what it judged.
func TestAMergeOnTheForgeSettlesTheMergeGatesVerdict(t *testing.T) {
	accepted := runnerv1.Ship{Verdict: ship.Accepted, MergeGateDecision: ship.GateApprove, MergeGateRisk: ship.RiskLow}
	by := func(login string, after time.Duration) func(time.Time) forge.Commit {
		return func(verdict time.Time) forge.Commit {
			return forge.Commit{SHA: login, Login: login, At: verdict.Add(after)}
		}
	}
	bot := func(verdict time.Time) forge.Commit {
		return forge.Commit{SHA: "bot", Login: "lint[bot]", Bot: true, At: verdict.Add(time.Minute)}
	}
	for _, test := range []struct {
		name    string
		commits []func(time.Time) forge.Commit
		readErr error
		mayErr  error
		want    jobs.Agreement
	}{
		{"nobody committed", nil, nil, nil, jobs.Agreement{Agreed: 1}},
		{"a person committed before the verdict", []func(time.Time) forge.Commit{by("ana", -time.Minute)}, nil, nil, jobs.Agreement{Agreed: 1}},
		{"a person committed after it", []func(time.Time) forge.Commit{by("ana", time.Minute)}, nil, nil, jobs.Agreement{TooLoose: 1}},
		{"Jidoka updated the branch", []func(time.Time) forge.Commit{by("jidoka-bot", time.Minute)}, nil, nil, jobs.Agreement{Agreed: 1}},
		{"a bot committed", []func(time.Time) forge.Commit{bot}, nil, nil, jobs.Agreement{Agreed: 1}},
		{"somebody else committed", []func(time.Time) forge.Commit{by("mallory", time.Minute)}, nil, nil, jobs.Agreement{}},
		{"somebody the forge does not name committed", []func(time.Time) forge.Commit{by("", time.Minute)}, nil, nil, jobs.Agreement{}},
		{"a person and somebody else committed", []func(time.Time) forge.Commit{by("ana", time.Minute), by("mallory", time.Minute)}, nil, nil, jobs.Agreement{TooLoose: 1}},
		{"the commits cannot be read", nil, errors.New("502 Bad Gateway"), nil, jobs.Agreement{}},
		{"who may start jobs cannot be read", []func(time.Time) forge.Commit{by("ana", time.Minute)}, nil, errors.New("database is gone"), jobs.Agreement{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			e, _, job := handedOver(t, false, &accepted)
			e.Handle = "jidoka-bot"
			e.MayStartJobs = func(_ context.Context, login string) (bool, error) {
				return login == "ana" && test.mayErr == nil, test.mayErr
			}
			listed := jobOf(t, e, job.ID)
			if listed.MergeGateAt == nil {
				t.Fatalf("job = %+v, want its verdict waiting for an answer", listed)
			}
			var commits []forge.Commit
			for _, commit := range test.commits {
				commits = append(commits, commit(*listed.MergeGateAt))
			}
			fake := fakeForge(e)
			fake.SetCommits("owner/repo", 42, commits...)
			fake.PullCommitsErr = test.readErr
			mergedAt := listed.MergeGateAt.Add(time.Hour)
			fake.FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) {
				return &forge.PR{Number: 42, Merged: true, ChangedAt: mergedAt}, nil
			}
			if err := e.checkPR(t.Context(), listed); err != nil {
				t.Fatal(err)
			}
			got := jobOf(t, e, job.ID)
			if got.State != jobs.Done || got.Agreement != test.want || got.MergeGateAt != nil {
				t.Fatalf("job is %s with agreement %+v, waiting since %v, want done with %+v", got.State, got.Agreement, got.MergeGateAt, test.want)
			}
		})
	}
}
