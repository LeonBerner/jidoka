package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/fakegh"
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

// An eval replays a merged job with the factory on disk, from the commit the job started from.
// Its pull request is closed with its branch deleted, never merged, even though auto-merge is on
// and the merge gate approves.
func TestAnEvalReplaysAJobWithACandidateFactoryAndNeverMerges(t *testing.T) {
	s := startWith(t, options{claude: changingClaude})
	base := git(t, t.TempDir(), "ls-remote", s.remote, "refs/heads/main")[:40]
	original := s.createPromptJob(t, "api:eval-original", "default", "Add a thing\n\nTHE REQUEST")
	done := s.waitForState(t, original.Id, jobs.Done)
	if merged := s.github.Merged(); len(merged) != 1 {
		t.Fatalf("merged = %v, want the original's pull request", merged)
	}

	candidate := filepath.Join(t.TempDir(), "factory")
	shippedFactory(t, candidate)
	implement := filepath.Join(candidate, "agents", "implement.md")
	writeFile(t, implement, readFile(t, implement)+"\nCANDIDATE MARKER: keep the change small.\n", 0o600)

	started := s.jidokaCLI(t, "eval", "start", "--factory", candidate, original.Id)
	name := regexp.MustCompile(`Started eval ([0-9a-f]{64}) with 1 eval job:`).FindStringSubmatch(started)
	if name == nil {
		t.Fatalf("eval start printed:\n%s", started)
	}
	replays, err := s.store.EvalJobs(t.Context(), name[1])
	if err != nil || len(replays) != 1 {
		t.Fatalf("eval jobs = %+v, err = %v", replays, err)
	}
	replay := s.waitForState(t, replays[0].ID, jobs.Done)
	report := s.jidokaCLI(t, "eval", "report", "--wait", name[1])
	t.Logf("jidoka eval report:\n%s", report)
	if replay.BaseSHA != base || replay.ReplayOf != original.Id {
		t.Fatalf("eval job = %+v, want it to start from %s", replay, base)
	}
	// The eval job's pull request says nothing of how its agent worked, so
	// the merge gate cannot tell which factory made it. The original's does.
	if body := s.github.PRBody(done.PRNumber); !strings.Contains(body, "## Route") {
		t.Fatalf("the original's pull request has no route:\n%s", body)
	}
	if body := s.github.PRBody(replay.PRNumber); strings.Contains(body, "## Route") || strings.Contains(body, "playbook") {
		t.Fatalf("the eval job's pull request says how its agent worked:\n%s", body)
	}
	number := strconv.Itoa(replay.PRNumber)
	if merged, closed := s.github.Merged(), s.github.Closed(); len(merged) != 1 || !slices.Equal(closed, []string{number}) {
		t.Fatalf("merged = %v, closed = %v, want the eval job's pull request #%s closed, not merged", merged, closed, number)
	}
	if left := git(t, t.TempDir(), "ls-remote", s.remote, "refs/heads/"+replay.Branch()); left != "" {
		t.Fatalf("the eval job's branch is still on the remote: %s", left)
	}
	why := "Eval job `" + replay.ID + "` replayed `" + original.Id + "` for eval `" + name[1] + "`."
	if posted := s.github.Posted(); !slices.ContainsFunc(posted, func(post fakegh.Post) bool {
		return post.Number == replay.PRNumber && strings.HasPrefix(post.Body, why)
	}) {
		t.Fatalf("posted = %+v, want a comment on #%s that says why it closed", posted, number)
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
		"Eval " + name[1] + ": 1 eval job",
		original.Id + " 1 " + replay.ID,
		"done → done",
		"120 → 120",
		"$0.25 → $0.25",
		"+1 -0 in 1 file → +1 -0 in 1 file",
		"Live factory (1 job) → candidate (1 eval job that ended):",
		"Succeeded 1/1 → 1/1",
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
