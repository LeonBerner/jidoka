package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/runs"
)

func (s *system) startJob(t *testing.T, key, pipeline string) record.Job {
	t.Helper()
	created := s.createPromptJob(t, key, pipeline, "Add a thing\n\nTHE REQUEST")
	job, err := s.store.Job(t.Context(), created.Id)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func gatedFactory(output string) func(t *testing.T, directory string) {
	return func(t *testing.T, directory string) {
		writeFile(t, filepath.Join(directory, "pipelines", "gated.yaml"), fmt.Sprintf(`description: Test.
timeout: 5m
steps:
  - name: checkout
    run: gh repo clone "$TSUNE_REPO" . -- --quiet
  - name: before
    run: echo before >> %[1]s/steps
  - name: approve
    gate:
      message: Go on?
  - name: after
    run: echo after >> %[1]s/steps
`, output), 0o600)
	}
}

func TestAnApprovedGateRunsTheRestOfThePipeline(t *testing.T) {
	output := t.TempDir()
	s := startWith(t, options{factory: gatedFactory(output)})
	s.output = output
	job := s.startJob(t, "api:gated", "gated")
	s.waitForState(t, job.ID, jobs.Waiting)
	if _, err := s.jobClient().ApproveGate(t.Context(), withToken(connect.NewRequest(&tsunev1.ApproveGateRequest{JobId: job.ID}), s.token)); err != nil {
		t.Fatal(err)
	}
	s.waitForState(t, job.ID, jobs.Done)
	if steps := s.read(t, "steps"); steps != "before\nafter\n" {
		t.Fatalf("steps = %q", steps)
	}
	history, err := s.store.RunsOf(t.Context(), job.ID)
	if err != nil || len(history) != 2 || history[0].Status != runs.Waiting || history[1].Status != runs.Succeeded || history[1].ResumeFromStep != "after" {
		t.Fatalf("runs = %+v, err = %v", history, err)
	}
}

func TestAJobSentBackFromItsGateFixesItsOwnWorkAndReachesTheGateAgain(t *testing.T) {
	output := t.TempDir()
	s := startWith(t, options{factory: func(t *testing.T, directory string) {
		writeFile(t, filepath.Join(directory, "pipelines", "reviewed.yaml"), fmt.Sprintf(`description: Test.
timeout: 5m
steps:
  - name: checkout
    run: gh repo clone "$TSUNE_REPO" . -- --quiet
  - name: plan
    run: echo plan >> %[1]s/steps
  - name: implement
    run: |
      echo implement >> %[1]s/steps
      if grep -q "Sent back gate" "$TSUNE_DIR/prompt.md"; then
        cp "$TSUNE_DIR/prompt.md" %[1]s/second-prompt
        cat greeting.txt draft.txt > %[1]s/kept
        echo hello > greeting.txt
      else
        printf 'helo\n' > greeting.txt
        git add greeting.txt
        git -c user.name=Job -c user.email=job@example.com commit --quiet -m "Add a greeting"
        echo rough > draft.txt
      fi
  - name: approve
    gate:
      message: Go on?
      send_back_to: implement
  - name: after
    run: cat greeting.txt >> %[1]s/steps
`, output), 0o600)
	}})
	s.output = output
	job := s.startJob(t, "api:reviewed", "reviewed")
	s.waitForState(t, job.ID, jobs.Waiting)
	change := func() *tsunev1.GetGateChangeResponse {
		t.Helper()
		response, err := s.jobClient().GetGateChange(t.Context(), withToken(connect.NewRequest(&tsunev1.GetGateChangeRequest{JobId: job.ID}), s.token))
		if err != nil {
			t.Fatal(err)
		}
		return response.Msg
	}
	first := change()
	if len(first.Commits) != 1 || first.Commits[0].Subject != "Add a greeting" || first.Commits[0].Files[0].Path != "greeting.txt" ||
		len(first.Uncommitted) != 1 || first.Uncommitted[0].Path != "draft.txt" {
		t.Fatalf("change = %v", first)
	}

	sent, err := s.jobClient().SendBackGate(t.Context(), withToken(connect.NewRequest(&tsunev1.SendBackGateRequest{
		JobId: job.ID, Message: "Almost.", RunId: first.RunId,
		Comments: []*tsunev1.LineComment{
			{Commit: first.Commits[0].Sha, Path: "greeting.txt", Line: 1, Body: "Fix the spelling."},
			{Path: "draft.txt", Line: 1, Body: "Is this needed?"},
		},
	}), s.token))
	if err != nil || sent.Msg.Job.Gate.GetDecision() != tsunev1.GateDecision_GATE_DECISION_SENT_BACK {
		t.Fatalf("SendBackGate = %v, %v", sent, err)
	}
	eventually(t, "the job to reach its gate again", func() bool {
		history, err := s.store.RunsOf(t.Context(), job.ID)
		return err == nil && len(history) == 2 && history[1].Status == runs.Waiting
	})
	s.waitForState(t, job.ID, jobs.Waiting)
	if kept := s.read(t, "kept"); kept != "helo\nrough\n" {
		t.Fatalf("the second run started with %q, want the first run's work", kept)
	}
	prompt := s.read(t, "second-prompt")
	for _, want := range []string{
		`Sent back gate "approve" to step "implement": Almost.`,
		"greeting.txt, line 1, in commit " + first.Commits[0].Sha[:12] + ":\n> helo\nFix the spelling.",
		"draft.txt, line 1, not committed:\n> rough\nIs this needed?",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt = %s\nwant %q in it", prompt, want)
		}
	}
	second := change()
	if second.RunId == first.RunId || len(second.Commits) != 1 || len(second.Uncommitted) != 2 {
		t.Fatalf("the change after the fix = %v", second)
	}

	if _, err := s.jobClient().ApproveGate(t.Context(), withToken(connect.NewRequest(&tsunev1.ApproveGateRequest{JobId: job.ID}), s.token)); err != nil {
		t.Fatal(err)
	}
	s.waitForState(t, job.ID, jobs.Done)
	if steps := s.read(t, "steps"); steps != "plan\nimplement\nimplement\nhello\n" {
		t.Fatalf("steps = %q, want plan once and the fixed greeting", steps)
	}
}

func TestTheForgeGetsTheChangeThatTheGateShowed(t *testing.T) {
	s := startWith(t, options{factory: func(t *testing.T, directory string) {
		writeFile(t, filepath.Join(directory, "pipelines", "shown.yaml"), `description: Test.
timeout: 5m
steps:
  - name: checkout
    run: gh repo clone "$TSUNE_REPO" . -- --quiet
  - name: implement
    run: |
      echo hello > greeting.txt
      git add greeting.txt
      git commit --quiet -F - <<'EOF'
      Add a greeting

      See:

      diff --git a/other.txt b/other.txt
      new file mode 100644
      --- /dev/null
      +++ b/other.txt
      @@ -0,0 +1 @@
      +other
      EOF
  - name: approve
    gate:
      message: Go on?
  - name: push
    run: git push --quiet origin "HEAD:refs/heads/$TSUNE_BRANCH"
`, 0o600)
	}})
	job := s.startJob(t, "api:shown", "shown")
	s.waitForState(t, job.ID, jobs.Waiting)
	change, err := s.jobClient().GetGateChange(t.Context(), withToken(connect.NewRequest(&tsunev1.GetGateChangeRequest{JobId: job.ID}), s.token))
	if err != nil {
		t.Fatal(err)
	}
	var shown []string
	for _, commit := range change.Msg.Commits {
		for _, file := range commit.Files {
			shown = append(shown, file.Path)
		}
	}
	if _, err := s.jobClient().ApproveGate(t.Context(), withToken(connect.NewRequest(&tsunev1.ApproveGateRequest{JobId: job.ID}), s.token)); err != nil {
		t.Fatal(err)
	}
	s.waitForState(t, job.ID, jobs.Done)
	pushed := strings.Fields(git(t, s.remote, "diff", "--name-only", "main", "refs/heads/"+job.Branch()))
	if !slices.Equal(pushed, shown) || !slices.Equal(shown, []string{"greeting.txt"}) {
		t.Fatalf("the gate showed %q, and the forge got %q", shown, pushed)
	}
}

func TestTheAPIShowsAMergeAgainstEachOfItsParents(t *testing.T) {
	s := startWith(t, options{factory: func(t *testing.T, directory string) {
		writeFile(t, filepath.Join(directory, "pipelines", "merged.yaml"), `description: Test.
timeout: 5m
steps:
  - name: checkout
    run: gh repo clone "$TSUNE_REPO" . -- --quiet
  - name: implement
    run: |
      git switch --quiet -c side
      echo side > side.txt
      git add side.txt
      git commit --quiet -m Side
      git switch --quiet -
      echo own > own.txt
      git add own.txt
      git commit --quiet -m Own
      git merge --quiet -s ours -m Merge side
      git commit --quiet --allow-empty -m Empty
  - name: approve
    gate:
      message: Go on?
  - name: after
    run: "true"
`, 0o600)
	}})
	job := s.startJob(t, "api:merged", "merged")
	s.waitForState(t, job.ID, jobs.Waiting)
	change, err := s.jobClient().GetGateChange(t.Context(), withToken(connect.NewRequest(&tsunev1.GetGateChangeRequest{JobId: job.ID}), s.token))
	if err != nil {
		t.Fatal(err)
	}
	commits := map[string]*tsunev1.CommitChange{}
	for _, commit := range change.Msg.Commits {
		commits[commit.Subject] = commit
		if commit.Subject != "Merge" && len(commit.Parents) != 0 {
			t.Errorf("commit %s has the parents %v, and it is no merge", commit.Subject, commit.Parents)
		}
	}
	if empty := commits["Empty"]; empty == nil || len(empty.Files) != 0 {
		t.Errorf("the empty commit = %v, want it with no file", empty)
	}
	merge := commits["Merge"]
	if merge == nil || len(merge.Parents) != 2 {
		t.Fatalf("the merge = %v, want its change against two parents", merge)
	}
	own, side := merge.Parents[0], merge.Parents[1]
	if own.Sha != commits["Own"].Sha || len(own.Files) != 0 {
		t.Errorf("against its first parent = %v, want no file", own)
	}
	kinds := map[string]tsunev1.FileChangeKind{}
	for _, file := range side.Files {
		kinds[file.Path] = file.Kind
	}
	if side.Sha != commits["Side"].Sha || len(kinds) != 2 || kinds["side.txt"] != tsunev1.FileChangeKind_FILE_CHANGE_KIND_DELETED || kinds["own.txt"] != tsunev1.FileChangeKind_FILE_CHANGE_KIND_ADDED {
		t.Errorf("against its second parent = %v, want side.txt deleted and own.txt added", side)
	}
}

func TestCancellingAJobEndsItAndItsRun(t *testing.T) {
	output := t.TempDir()
	s := startWith(t, options{factory: func(t *testing.T, directory string) {
		writeFile(t, filepath.Join(directory, "pipelines", "slow.yaml"), fmt.Sprintf(`description: Test.
timeout: 5m
steps:
  - name: wait
    run: touch %[1]s/started; while [ ! -f %[1]s/release ]; do sleep 0.05; done
`, output), 0o600)
	}})
	job := s.startJob(t, "api:slow", "slow")
	eventually(t, "the step to start", func() bool {
		_, err := os.Stat(filepath.Join(output, "started"))
		return err == nil
	})
	if _, err := s.jobClient().CancelJob(t.Context(), withToken(connect.NewRequest(&tsunev1.CancelJobRequest{JobId: job.ID}), s.token)); err != nil {
		t.Fatal(err)
	}
	s.waitForState(t, job.ID, jobs.Cancelled)
	// The step ends before the runner's next heartbeat would stop it.
	writeFile(t, filepath.Join(output, "release"), "", 0o600)
	eventually(t, "the run to end cancelled", func() bool {
		history, err := s.store.RunsOf(t.Context(), job.ID)
		return err == nil && len(history) == 1 && history[0].Status == runs.Cancelled
	})
}
