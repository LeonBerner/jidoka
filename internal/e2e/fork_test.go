package e2e

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

func TestAForkStartsWhereTheFirstJobStartedAndWaitsForAPerson(t *testing.T) {
	s := startWith(t, options{claude: historyClaude})
	base := git(t, t.TempDir(), "ls-remote", s.remote, "refs/heads/main")[:40]
	first := s.createPromptJob(t, "api:fork-first", "default", "Add a thing\n\nTHE REQUEST")
	done := s.waitForState(t, first.Id, jobs.Done)
	if merged := s.github.Merged(); len(merged) != 1 {
		t.Fatalf("merged = %v, want the first job's pull request", merged)
	}
	here := t.TempDir()
	later := git(t, here, "--git-dir", s.remote, "rev-parse", "refs/heads/"+done.Branch())
	git(t, here, "--git-dir", s.remote, "update-ref", "refs/heads/main", later)

	forked, err := s.jobClient().ForkJob(t.Context(), withToken(connect.NewRequest(&jidokav1.ForkJobRequest{Key: "one", JobId: first.Id, Prompt: "Add it another way"}), s.token))
	if err != nil {
		t.Fatal(err)
	}
	id := forked.Msg.Job.Id
	fork := s.waitForState(t, id, jobs.PRReady)
	if fork.PRNumber == 0 || fork.PRNumber == done.PRNumber {
		t.Fatalf("the fork's pull request is #%d, and the first job's is #%d", fork.PRNumber, done.PRNumber)
	}
	if start := git(t, here, "--git-dir", s.remote, "merge-base", later, "refs/heads/"+fork.Branch()); start != base {
		t.Errorf("the fork's branch starts at %s, want %s", start, base)
	}
	environment := s.read(t, "env-"+id)
	for _, want := range []string{"JIDOKA_START_SHA=" + base, "JIDOKA_BASE_REF=origin/HEAD", "JIDOKA_AUTO_MERGE=false"} {
		if !strings.Contains(environment, want) {
			t.Errorf("missing %s in the fork's environment:\n%s", want, environment)
		}
	}
	if merged := s.github.Merged(); len(merged) != 1 {
		t.Errorf("merged = %v, want the fork's pull request to wait for a person", merged)
	}
}
