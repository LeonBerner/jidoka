package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

// changingClaude is claudeScript with an agent whose commit changes a file, so the change has a size.
func changingClaude(output string) string {
	return strings.Replace(claudeScript(output), "git commit --quiet --allow-empty -m 'use postgres'",
		"echo postgres >> database.txt && git add database.txt && git commit --quiet -m 'use postgres'", 1)
}

// jidokaCLI runs the jidoka binary built from this tree against the control plane, as an operator does.
func (s *system) jidokaCLI(t *testing.T, args ...string) string {
	t.Helper()
	args = append(args, "--url", "http://"+s.address, "--token", s.token)
	command := exec.Command(filepath.Join(jidokaBin, "jidoka"), args...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("jidoka %s: %v\n%s", strings.Join(args, " "), err, output)
	}
	return string(output)
}

// An eval replays a merged job with the factory on disk, from the commit the job started from,
// and its pull request is left open even though auto-merge is on and the merge gate approves.
func TestAnEvalReplaysAJobWithACandidateFactoryAndNeverMerges(t *testing.T) {
	s := startWith(t, options{claude: changingClaude})
	base := git(t, t.TempDir(), "ls-remote", s.remote, "refs/heads/main")[:40]
	original := s.createPromptJob(t, "api:eval-original", "default", "Add a thing\n\nTHE REQUEST")
	s.waitForState(t, original.Id, jobs.Done)
	if merged := s.github.Merged(); len(merged) != 1 {
		t.Fatalf("merged = %v, want the original's pull request", merged)
	}

	candidate := filepath.Join(t.TempDir(), "factory")
	shippedFactory(t, candidate)
	implement := filepath.Join(candidate, "agents", "implement.md")
	writeFile(t, implement, readFile(t, implement)+"\nCANDIDATE MARKER: keep the change small.\n", 0o600)

	started := s.jidokaCLI(t, "eval", "start", "--factory", candidate, original.Id)
	name := regexp.MustCompile(`Started eval ([0-9a-f]{64}) with 1 job`).FindStringSubmatch(started)
	if name == nil {
		t.Fatalf("eval start printed:\n%s", started)
	}
	report := s.jidokaCLI(t, "eval", "report", "--wait", name[1])
	t.Logf("jidoka eval report:\n%s", report)

	replays, err := s.store.EvalJobs(t.Context(), name[1])
	if err != nil || len(replays) != 1 {
		t.Fatalf("eval jobs = %+v, err = %v", replays, err)
	}
	replay := s.waitForState(t, replays[0].ID, jobs.PRReady)
	if replay.BaseSHA != base || replay.ReplayOf != original.Id {
		t.Fatalf("eval job = %+v, want it to start from %s", replay, base)
	}
	if merged := s.github.Merged(); len(merged) != 1 {
		t.Fatalf("merged = %v, want the eval job's pull request left open", merged)
	}
	if args := s.read(t, "args"); !strings.Contains(args, "CANDIDATE MARKER") {
		t.Fatalf("the eval run did not use the candidate's agent:\n%s", args)
	}
	environment := s.read(t, "env")
	for _, want := range []string{"JIDOKA_BASE_SHA=" + base, "JIDOKA_BASE_REF=" + base, "JIDOKA_AUTO_MERGE=false"} {
		if !strings.Contains(environment, want) {
			t.Fatalf("missing %s in the eval run's environment:\n%s", want, environment)
		}
	}
	for _, want := range []string{
		"Eval " + name[1] + ": 1 job",
		original.Id, replay.ID,
		"done → pr_ready",
		"120 → 120",
		"$0.25 → $0.25",
		"+1 -0 in 1 file → +1 -0 in 1 file",
		"over the 1 pair whose eval job ended",
		"Succeeded 1 → 1",
	} {
		if !strings.Contains(strings.Join(strings.Fields(report), " "), want) {
			t.Fatalf("the report lacks %q:\n%s", want, report)
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
