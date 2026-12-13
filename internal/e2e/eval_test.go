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
	"github.com/LeonBerner/jidoka/internal/forgeauth"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// changingClaude is claudeScript with an agent whose commit changes a file, so the change has a size.
func changingClaude(output string) string {
	return strings.Replace(claudeScript(output), "git commit --quiet --allow-empty -m 'use postgres'",
		"echo postgres >> database.txt && git add database.txt && git commit --quiet -m 'use postgres'", 1)
}

// historyClaude is changingClaude with an implement step that first records, in files named after
// its job, what its workspace lets it see: its environment, every ref, every commit a ref or a
// reflog reaches, every object, and whether it has the commit in the output directory's later file.
func historyClaude(output string) string {
	return strings.Replace(changingClaude(output), "env > "+output+"/env\n", "env > "+output+"/env\n"+`job=$JIDOKA_JOB_ID
env > `+output+`/env-$job
git for-each-ref --format='%(refname) %(objectname)' > `+output+`/refs-$job
git rev-list --all --reflog > `+output+`/commits-$job
git cat-file --batch-all-objects --batch-check='%(objectname)' > `+output+`/objects-$job
later=$(cat `+output+`/later 2> /dev/null || true)
if [ -n "$later" ] && git cat-file -e "$later^{commit}" 2> /dev/null; then echo yes; else echo no; fi > `+output+`/reaches-later-$job
`, 1)
}

// sortedLines is the lines of text, sorted.
func sortedLines(text string) []string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	slices.Sort(lines)
	return lines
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
// and the merge gate approves. Its agent sees no history after that commit, though the original's
// change has landed on main since, and it holds no forge token to fetch it with.
func TestAnEvalReplaysAJobWithACandidateFactoryAndNeverMerges(t *testing.T) {
	s := startWith(t, options{claude: historyClaude})
	base := git(t, t.TempDir(), "ls-remote", s.remote, "refs/heads/main")[:40]
	original := s.createPromptJob(t, "api:eval-original", "default", "Add a thing\n\nTHE REQUEST")
	done := s.waitForState(t, original.Id, jobs.Done)
	if merged := s.github.Merged(); len(merged) != 1 {
		t.Fatalf("merged = %v, want the original's pull request", merged)
	}
	// The original's change lands on main and gets a tag, and its branch stays, as on a forge.
	here := t.TempDir()
	later := git(t, here, "--git-dir", s.remote, "rev-parse", "refs/heads/"+done.Branch())
	git(t, here, "--git-dir", s.remote, "update-ref", "refs/heads/main", later)
	git(t, here, "--git-dir", s.remote, "update-ref", "refs/tags/v1", later)
	writeFile(t, filepath.Join(s.output, "later"), later, 0o600)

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
	// The eval job's agent has base and the history before it, and nothing later: no ref, reflog
	// or unreachable object holds the original's change, and main and origin/HEAD are at base.
	if reaches := s.read(t, "reaches-later-"+replay.ID); reaches != "no\n" {
		t.Errorf("the eval job's agent has %s, a commit after its base", later)
	}
	if commits, want := sortedLines(s.read(t, "commits-"+replay.ID)), sortedLines(git(t, here, "--git-dir", s.remote, "rev-list", base)); !slices.Equal(commits, want) {
		t.Errorf("the eval job's agent reaches the commits %v, want %v", commits, want)
	}
	var reachable []string
	for _, line := range sortedLines(git(t, here, "--git-dir", s.remote, "rev-list", "--objects", base)) {
		reachable = append(reachable, strings.Fields(line)[0])
	}
	slices.Sort(reachable)
	if objects := sortedLines(s.read(t, "objects-"+replay.ID)); !slices.Equal(objects, reachable) {
		t.Errorf("the eval job's agent has the objects %v, want only those of base and before, %v", objects, reachable)
	}
	wantRefs := []string{"refs/heads/" + replay.Branch() + " " + base, "refs/heads/main " + base, "refs/remotes/origin/HEAD " + base, "refs/remotes/origin/main " + base}
	if refs := sortedLines(s.read(t, "refs-"+replay.ID)); !slices.Equal(refs, wantRefs) {
		t.Errorf("the eval job's agent has the refs %q, want %q", refs, wantRefs)
	}
	// Nor can it fetch what is later: it holds no forge token. The original's agent held one.
	for _, variable := range forgeauth.TokenVariables {
		if env := "\n" + s.read(t, "env-"+replay.ID); strings.Contains(env, "\n"+variable+"=") {
			t.Errorf("the eval job's agent has %s", variable)
		}
		if env := "\n" + s.read(t, "env-"+original.Id); !strings.Contains(env, "\n"+variable+"=") {
			t.Errorf("the original's agent has no %s", variable)
		}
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

// fixingClaude is claudeScript with an agent whose commit fixes calc.txt and
// adds calc.test.sh, a test of the fix, unless its prompt carries SKIP THE FIX,
// when it changes notes.txt instead.
func fixingClaude(output string) string {
	return strings.Replace(claudeScript(output), "git commit --quiet --allow-empty -m 'use postgres'", `case "$*" in
*"SKIP THE FIX"*) echo note >> notes.txt && git add notes.txt;;
*) echo fixed > calc.txt && echo 'grep -qx fixed calc.txt' > calc.test.sh && git add calc.txt calc.test.sh;;
esac
git commit --quiet -m 'use postgres'`, 1)
}

// heldOutCandidate writes the shipped factory to a new folder with the
// held-out tests at the end of its merge gate run, as measure_router.py
// --holdout-command does, and with marker in the implement agent's prompt.
func heldOutCandidate(t *testing.T, marker string) string {
	t.Helper()
	candidate := filepath.Join(t.TempDir(), "factory")
	shippedFactory(t, candidate)
	pipeline := filepath.Join(candidate, "pipelines", "default.yaml")
	writeFile(t, pipeline, readFile(t, pipeline)+`
  - name: holdout
    run: jidoka holdout -- sh -c 'for test in $JIDOKA_HOLDOUT_FILES; do sh "$test" || exit 1; done'
`, 0o600)
	implement := filepath.Join(candidate, "agents", "implement.md")
	writeFile(t, implement, readFile(t, implement)+"\n"+marker+"\n", 0o600)
	return candidate
}

// An eval job's merge gate run runs the tests the replayed job's merged pull
// request added on the eval job's work: they pass for a replay that makes the
// same fix and fail for one that does not, and the comparison judges the two
// evals by them.
func TestAnEvalJobRunsTheHeldOutTestsOfTheJobItReplays(t *testing.T) {
	s := startWith(t, options{claude: fixingClaude})
	original := s.createPromptJob(t, "api:held-out-original", "default", "Fix calc\n\nTHE REQUEST")
	done := s.waitForState(t, original.Id, jobs.Done)
	if done.PRState != jobs.PRMerged {
		t.Fatalf("original = %+v, want its pull request merged", done)
	}

	start := func(candidate string) (string, jobstore.Job) {
		t.Helper()
		started := s.jidokaCLI(t, "eval", "start", "--factory", candidate, original.Id)
		name := regexp.MustCompile(`Started eval ([0-9a-f]{64}) with 1 eval job:`).FindStringSubmatch(started)
		if name == nil {
			t.Fatalf("eval start printed:\n%s", started)
		}
		replays, err := s.store.EvalJobs(t.Context(), name[1])
		if err != nil || len(replays) != 1 {
			t.Fatalf("eval jobs = %+v, err = %v", replays, err)
		}
		return name[1], s.waitForState(t, replays[0].ID, jobs.Done)
	}
	fixed, fixedJob := start(heldOutCandidate(t, "KEEP THE FIX"))
	skipped, skippedJob := start(heldOutCandidate(t, "SKIP THE FIX"))

	for _, test := range []struct {
		name, eval, row, total string
		job                    jobstore.Job
	}{
		{name: "the replay that fixes calc", eval: fixed, job: fixedJob, row: "passed", total: "Held-out tests passed - → 1/1"},
		{name: "the replay that does not", eval: skipped, job: skippedJob, row: "failed", total: "Held-out tests passed - → 0/1"},
	} {
		report := strings.Join(strings.Fields(s.jidokaCLI(t, "eval", "report", test.eval)), " ")
		row := original.Id + " 1 " + test.job.ID
		if !strings.Contains(report, test.total) || !regexp.MustCompile(regexp.QuoteMeta(row)+` .* `+test.row+`\b`).MatchString(report) {
			t.Fatalf("%s: the report lacks %q or %q on its row:\n%s", test.name, test.total, test.row, report)
		}
	}
	compared := strings.Join(strings.Fields(s.jidokaCLI(t, "eval", "compare", "fixed="+fixed, "skipped="+skipped)), " ")
	t.Logf("jidoka eval compare:\n%s", compared)
	if want := "fixed vs skipped: fixed is better on held-out tests. Held-out tests pass a trial 100% against 0%"; !strings.Contains(compared, want) {
		t.Fatalf("the comparison lacks %q:\n%s", want, compared)
	}
	// Only the merge gate run learns which pull request holds the tests; the
	// agent the eval tries does not.
	if environment := s.read(t, "env"); strings.Contains(environment, "JIDOKA_REPLAY_PR") || !strings.Contains(environment, "JIDOKA_BASE_SHA") {
		t.Fatalf("the eval job's agent ran with:\n%s", environment)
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
