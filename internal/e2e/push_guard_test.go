package e2e

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

// A change to a CI workflow would run with the repository's secrets as soon as
// it is pushed, so the push is held and the forge never sees the branch. A
// person who looked at it runs the job again from publish and allows it, and
// the merge gate run's tripwire still leaves the pull request to a person.
func TestAWorkflowChangeIsHeldUntilAPersonAllowsThePush(t *testing.T) {
	s := startWith(t, options{claude: func(output string) string {
		return "#!/bin/sh\n" + fakeLaterSteps(output) + `cat > /dev/null
echo '- None.' > "$JIDOKA_DIR/assumptions.md"
mkdir -p .github/workflows
echo 'on: push' > .github/workflows/ci.yml
git add --all
git commit --quiet -m 'change the workflow'
`
	}})
	branches := func() string { return git(t, s.remote, "for-each-ref", "--format=%(refname:short)", "refs/heads") }

	created := s.createPromptJob(t, "held-push", "default", "Change the workflow")
	s.waitForState(t, created.Id, jobs.Failed)
	held := s.jobDetail(t, created.Id)
	if push := held.Job.HeldPush; push.GetStep() != "publish" || !slices.Equal(push.GetFindings(), []string{"changes protected path .github/workflows/ci.yml"}) {
		t.Fatalf("held push = %v", push)
	}
	if run := held.Runs[len(held.Runs)-1]; !run.HasCheckpoint || !run.HasPatch {
		t.Fatalf("run = %v, want its change saved as a patch and a checkpoint", run)
	}
	if got := branches(); got != "main" {
		t.Fatalf("the remote has branches %q, want only main", got)
	}

	if _, err := s.jobClient().RerunJob(t.Context(), withToken(connect.NewRequest(&jidokav1.RerunJobRequest{JobId: created.Id, FromStep: "publish", AllowHeldPush: true}), s.token)); err != nil {
		t.Fatal(err)
	}
	s.waitForState(t, created.Id, jobs.PRReady)
	if got := branches(); !strings.Contains(got, "jidoka/"+created.Id) {
		t.Fatalf("the remote has branches %q, want the job's", got)
	}
	if merged := s.github.Merged(); len(merged) != 0 {
		t.Fatalf("merged = %v, want the tripwire to leave the pull request to a person", merged)
	}
}

// A pipeline's own scanner judges the change too, with no forge token in
// reach, and one that finds something holds the push.
func TestAPipelinesScannerHoldsAPush(t *testing.T) {
	saw := filepath.Join(t.TempDir(), "saw")
	s := startWith(t, options{claude: claudeScript, factory: func(t *testing.T, directory string) {
		writeFile(t, filepath.Join(directory, "pipelines", "scanned.yaml"), "extends: default\ndescription: Scanned.\npush_guard:\n  scanner: '{ env; cat; } > "+saw+"; echo leaked; exit 1'\n", 0o600)
	}})
	created := s.createPromptJob(t, "scanned", "scanned", "Add a thing")
	s.waitForState(t, created.Id, jobs.Failed)
	if findings := strings.Join(s.job(t, created.Id).HeldPush.GetFindings(), ";"); !strings.Contains(findings, "does not pass the scanner (exit status 1)") {
		t.Fatalf("findings = %q", findings)
	}
	body, err := os.ReadFile(saw)
	if err != nil {
		t.Fatal(err)
	}
	if text := string(body); strings.Contains(text, "GH_TOKEN=") || strings.Contains(text, "GITHUB_TOKEN=") || !strings.Contains(text, "JIDOKA_BASE_REF=") {
		t.Fatalf("the scanner's environment:\n%s", text)
	}
}
