package e2e

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// holdForAPerson runs a job of the shipped default pipeline whose merge gate
// asks for a person, and waits until its pull request waits for one.
func (s *system) holdForAPerson(t *testing.T) jobstore.Job {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.output, "gate"), []byte(`{"decision":"human_review","risk":"high","reason":"Adds a destructive SQL database migration."}`), 0o600); err != nil {
		t.Fatal(err)
	}
	job := s.createJobRecord(t)
	held := s.waitForState(t, job.ID, jobs.PRReady)
	if held.PRNumber == 0 || len(s.github.Merged()) != 0 {
		t.Fatalf("job = %+v, merged = %v; want its pull request held", held, s.github.Merged())
	}
	return held
}

// mergeFromJidoka asks the control plane to merge a job's pull request, as the
// web app's Merge does.
func (s *system) mergeFromJidoka(t *testing.T, id string) error {
	t.Helper()
	_, err := s.jobClient().MergePullRequest(t.Context(), withToken(connect.NewRequest(&jidokav1.MergePullRequestRequest{JobId: id}), s.token))
	return err
}

// A person merges a pull request the merge gate held, from Jidoka, after the
// forge refused it once. The refusal leaves the pull request held with the
// forge's reason. The merge ends the job once its workflow sees it, and the
// pull request and the job's history say who merged it.
func TestAPersonMergesAPullRequestTheMergeGateHeldFromJidoka(t *testing.T) {
	s := startWith(t, options{claude: claudeScript})
	held := s.holdForAPerson(t)

	s.github.FailOn("pr merge", "GraphQL: At least 1 approving review is required by reviewers with write access. (mergePullRequest)")
	err := s.mergeFromJidoka(t, held.ID)
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "GitHub refused to merge pull request #"+strconv.Itoa(held.PRNumber)+": GraphQL: At least 1 approving review") {
		t.Fatalf("err = %v, want the forge's refusal", err)
	}
	if job, err := s.store.Job(t.Context(), held.ID); err != nil || job.State != jobs.PRReady || len(s.github.Merged()) != 0 {
		t.Fatalf("job = %+v, err = %v, merged = %v; want it still held", job, err, s.github.Merged())
	}

	s.github.Recover()
	if err := s.mergeFromJidoka(t, held.ID); err != nil {
		t.Fatal(err)
	}
	done := s.waitForState(t, held.ID, jobs.Done)
	if done.PRState != jobs.PRMerged || !slices.Equal(s.github.Merged(), []string{strconv.Itoa(held.PRNumber)}) {
		t.Fatalf("job = %+v, merged = %v; want its pull request merged once", done, s.github.Merged())
	}
	eventually(t, "a comment on the pull request that says who merged it", func() bool {
		return slices.Contains(s.github.Posted(), fakegh.Post{Number: held.PRNumber, Body: forge.Mark("Merged from Jidoka by runner-1.")})
	})
	entries, err := s.store.Entries(t.Context(), held.ID)
	if err != nil || !slices.ContainsFunc(entries, func(entry jobstore.Entry) bool {
		return entry.Author == "runner-1" && entry.Body == "Merged pull request #"+strconv.Itoa(held.PRNumber)+"."
	}) {
		t.Fatalf("entries = %+v, err = %v; want who merged it", entries, err)
	}
}

// Commits pushed to a held pull request after the merge gate judged it are not
// merged from Jidoka: the merge gate has to judge them first.
func TestCommitsPushedAfterTheMergeGateKeepAPullRequestFromMergingFromJidoka(t *testing.T) {
	s := startWith(t, options{claude: claudeScript})
	held := s.holdForAPerson(t)

	work := filepath.Join(t.TempDir(), "work")
	git(t, filepath.Dir(work), "clone", "--quiet", "--branch", held.Branch(), s.remote, work)
	git(t, work, "commit", "--quiet", "--allow-empty", "-m", "a person's own change")
	git(t, work, "push", "--quiet", "origin", held.Branch())

	err := s.mergeFromJidoka(t, held.ID)
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "commits were pushed to pull request #"+strconv.Itoa(held.PRNumber)+" after the merge gate judged it") {
		t.Fatalf("err = %v, want the pushed commits named", err)
	}
	if merged := s.github.Merged(); len(merged) != 0 {
		t.Fatalf("merged = %v", merged)
	}
}
