package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

const (
	leakedToken = "ghp_0123456789abcdefABCDEF0123456789abcd"
	runSecret   = "not-a-known-shape-0123456789"
)

func runWithSecret(t *testing.T, request runnerv1.RunRequest) runnerv1.Completion {
	t.Helper()
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{
		Request: request, Root: root, GitHubToken: "token", Home: filepath.Join(root, "home"),
		Environment: []string{"PATH=" + os.Getenv("PATH"), "MY_API_KEY=" + runSecret},
		SecretNames: []string{"MY_API_KEY"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return RunSteps(t.Context(), request, workspace, t.TempDir())
}

func TestARunThatAddsASecretSavesNoCheckpoint(t *testing.T) {
	bare := initBareRemote(t)
	for name, test := range map[string]struct{ leak, want string }{
		"a token in a commit":              {`echo ` + leakedToken + ` > dev.env; git add dev.env; git commit -qm leak`, "a GitHub token at dev.env:1"},
		"a token in a file not committed":  {`echo ` + leakedToken + ` > dev.env`, "a GitHub token at dev.env:1"},
		"a value of the run in a commit":   {`echo "$MY_API_KEY" > dev.env; git add dev.env; git commit -qm leak`, "the value of a secret of this run at dev.env:1"},
		"a value of the run in a new file": {`echo "$MY_API_KEY" > dev.env`, "the value of a secret of this run at dev.env:1"},
	} {
		for end, last := range map[string]runnerv1.Step{
			"a step that fails": {Name: "last", Run: "exit 1"},
			"a gate":            {Name: "last", Gate: &runnerv1.Gate{Message: "Approve?"}},
		} {
			t.Run(name+" at "+end, func(t *testing.T) {
				result := runWithSecret(t, stepsRequest(
					runnerv1.Step{Name: "checkout", Run: checkoutScript(bare)},
					runnerv1.Step{Name: "implement", Run: test.leak},
					last,
					runnerv1.Step{Name: "after", Run: "true"},
				))
				if result.State != StateFailed || result.FailedStep != "last" || result.Checkpoint != nil {
					t.Fatalf("state = %q at %q, checkpoint = %+v", result.State, result.FailedStep, result.Checkpoint)
				}
				if !strings.Contains(result.Error, "the workspace holds a secret: it adds what looks like "+test.want) {
					t.Errorf("error = %q, want it to say where the secret is", result.Error)
				}
				if strings.Contains(result.Error, leakedToken) || strings.Contains(result.Error, runSecret) {
					t.Errorf("error = %q shows the secret", result.Error)
				}
			})
		}
	}
}

func TestACheckpointMasksTheSecretsInItsControlFiles(t *testing.T) {
	result := runWithSecret(t, stepsRequest(
		runnerv1.Step{Name: "checkout", Run: checkoutScript(initBareRemote(t))},
		runnerv1.Step{Name: "plan", Run: `echo "use $MY_API_KEY and ` + leakedToken + `" | tee "$JIDOKA_DIR/plan.md" > "$JIDOKA_DIR/assumptions.md"`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "plan.md"}},
		runnerv1.Step{Name: "after", Run: "true"},
	))
	if result.State != StateWaiting || result.Checkpoint == nil {
		t.Fatalf("result = %+v", result)
	}
	for _, name := range []string{"plan.md", "assumptions.md"} {
		if got := result.Checkpoint.ControlFiles[name]; got != "use *** and ***\n" {
			t.Errorf("%s = %q", name, got)
		}
	}
}

func TestAPersonCanStillAllowAPushThatWasHeldForASecret(t *testing.T) {
	bare := initBareRemote(t)
	const commit = `echo ` + leakedToken + ` > fixture.txt; git add fixture.txt; git commit -qm fixture`
	const hold = `echo '{"findings":["adds what looks like a GitHub token at fixture.txt:1"]}' > "$JIDOKA_DIR/push-held.json"; exit 1`
	held := func(implement string) runnerv1.Completion {
		return runWithSecret(t, stepsRequest(
			runnerv1.Step{Name: "checkout", Run: checkoutScript(bare)},
			runnerv1.Step{Name: "implement", Run: implement},
			runnerv1.Step{Name: "publish", Run: hold},
		))
	}
	first := held(commit)
	if first.PushHeld == nil || first.Checkpoint == nil {
		t.Fatalf("held = %+v, checkpoint = %+v, want both", first.PushHeld, first.Checkpoint)
	}

	allowed := stepsRequest(
		runnerv1.Step{Name: "checkout", Run: checkoutScript(bare)},
		runnerv1.Step{Name: "implement", Run: "exit 99"},
		runnerv1.Step{Name: "publish", Run: "grep -q " + leakedToken + " fixture.txt || exit 98; exit 1"},
	)
	allowed.ResumeFromStep, allowed.Checkpoint, allowed.PushAllowedBy = "publish", first.Checkpoint, "leon"
	if again := runWithSecret(t, allowed); again.Checkpoint == nil {
		t.Fatalf("error = %q, want a checkpoint after the allowed push failed", again.Error)
	}

	if result := held(commit + `; echo "$MY_API_KEY" > dev.env`); result.Checkpoint != nil {
		t.Fatal("a checkpoint holds a secret that the push guard never saw")
	}
}
