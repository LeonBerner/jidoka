package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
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
		"a value of the run in a commit":   {`echo "$MY_API_KEY" > dev.env; git add dev.env; git commit -qm leak`, "the value of MY_API_KEY at dev.env:1"},
		"a value of the run in a new file": {`echo "$MY_API_KEY" > dev.env`, "the value of MY_API_KEY at dev.env:1"},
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
		runnerv1.Step{Name: "plan", Run: `echo "use $MY_API_KEY and ` + leakedToken + `" | tee "$TSUNE_DIR/plan.md" > "$TSUNE_DIR/assumptions.md"`},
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
	const hold = `echo '{"findings":["adds what looks like a GitHub token at fixture.txt:1"]}' > "$TSUNE_DIR/push-held.json"; exit 1`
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
	allowed.ResumeFromStep, allowed.Checkpoint, allowed.PushAllowedBy, allowed.PushAllowed = "publish", first.Checkpoint, "leon", first.PushHeld.Findings
	if again := runWithSecret(t, allowed); again.Checkpoint == nil {
		t.Fatalf("error = %q, want a checkpoint after the allowed push failed", again.Error)
	}

	if result := held(commit + `; echo "$MY_API_KEY" > dev.env`); result.Checkpoint != nil {
		t.Fatal("a checkpoint holds a secret that the push guard never saw")
	}
}

const (
	holdPush  = `printf '{"findings":["adds what looks like a GitHub token at fixture.txt:1"]}' > "$TSUNE_DIR/push-held.json"; exit 1`
	addSecret = "echo " + leakedToken + " > fixture.txt\n" + commitAll
)

var seenFindings = []string{"adds what looks like a GitHub token at fixture.txt:1"}

func pushSteps(bare, work string, after ...runnerv1.Step) []runnerv1.Step {
	return append([]runnerv1.Step{
		{Name: "checkout", Run: checkoutScript(bare)},
		{Name: "work", Run: "set -e\n" + work},
		{Name: "tidy", Run: "true"},
	}, after...)
}

func resumeFrom(step string, steps []runnerv1.Step, checkpoint *runnerv1.Checkpoint) runnerv1.RunRequest {
	request := stepsRequest(steps...)
	request.ResumeFromStep, request.Checkpoint = step, checkpoint
	return request
}

func heldWithASecret(t *testing.T, bare string) *runnerv1.Checkpoint {
	t.Helper()
	held, _ := run(t, stepsRequest(pushSteps(bare, addSecret, runnerv1.Step{Name: "push", Run: holdPush})...))
	if held.PushHeld == nil || held.Checkpoint == nil {
		t.Fatalf("the held push = %s %q", held.State, held.Error)
	}
	return held.Checkpoint
}

var approveStep = runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Go on?"}}

func TestAGateStopsASecretThatNobodyAllowed(t *testing.T) {
	bare := seedRemote(t, "", "")
	steps := pushSteps(bare, "exit 99", approveStep, runnerv1.Step{Name: "push", Run: "true"})
	result, _ := run(t, resumeFrom("tidy", steps, heldWithASecret(t, bare)))
	if result.State != StateFailed || result.FailedStep != "approve" || !strings.Contains(result.Error, "fixture.txt:1") {
		t.Fatalf("the gate after a held push = %s %q, want it to stop at the secret", result.State, result.Error)
	}
}

func TestNoLaterGateStopsASecretThatAPersonAllowed(t *testing.T) {
	steps := func(bare, deploy string) []runnerv1.Step {
		return pushSteps(bare, "exit 99", runnerv1.Step{Name: "push", Run: "git push -q origin HEAD"}, runnerv1.Step{Name: "deploy", Run: "set -e\n" + deploy}, approveStep, runnerv1.Step{Name: "last", Run: "true"})
	}
	allow := func(bare, deploy string) runnerv1.Completion {
		request := resumeFrom("push", steps(bare, deploy), heldWithASecret(t, bare))
		request.PushAllowedBy, request.PushAllowed = "leon", seenFindings
		result, _ := run(t, request)
		return result
	}
	if result := allow(seedRemote(t, "", ""), "true"); result.State != StateWaiting {
		t.Errorf("the gate after an allowed push = %s %q", result.State, result.Error)
	}
	for name, deploy := range map[string]string{
		"the same commits":        "true",
		"a merge of a newer main": onNewerMain("echo n > n.txt") + pullMain,
	} {
		t.Run(name, func(t *testing.T) {
			bare := seedRemote(t, "", "")
			failed := allow(bare, "exit 1")
			if failed.FailedStep != "deploy" || failed.Checkpoint == nil {
				t.Fatalf("the step after an allowed push = %s %q", failed.State, failed.Error)
			}
			if result, _ := run(t, resumeFrom("deploy", steps(bare, deploy), failed.Checkpoint)); result.State != StateWaiting {
				t.Errorf("the gate of a later run = %s %q", result.State, result.Error)
			}
		})
	}
}

func TestARebaseKeepsWhatAPersonAllowed(t *testing.T) {
	bare := seedRemote(t, "", "")
	steps := func(deploy string) []runnerv1.Step {
		return pushSteps(bare, "exit 99", runnerv1.Step{Name: "push", Run: "git push -q origin HEAD"}, runnerv1.Step{Name: "deploy", Run: "set -e\n" + deploy}, approveStep, runnerv1.Step{Name: "last", Run: "true"})
	}
	request := resumeFrom("push", steps("exit 1"), heldWithASecret(t, bare))
	request.PushAllowedBy, request.PushAllowed = "leon", seenFindings
	failed, _ := run(t, request)
	if failed.FailedStep != "deploy" || failed.Checkpoint == nil {
		t.Fatalf("the step after an allowed push = %s %q", failed.State, failed.Error)
	}
	for _, allowed := range failed.Checkpoint.AllowedSecrets {
		if strings.Contains(allowed, leakedToken) {
			t.Errorf("the checkpoint keeps the secret in %q", allowed)
		}
	}
	rebase := onNewerMain("echo n > n.txt") + "git pull -q --rebase origin main\n"
	if result, _ := run(t, resumeFrom("deploy", steps(rebase), failed.Checkpoint)); result.State != StateWaiting {
		t.Errorf("the gate after a rebase = %s %q", result.State, result.Error)
	}
	other := strings.Replace(addSecret, "0123", "9999", 1)
	if result, _ := run(t, resumeFrom("deploy", steps(other), failed.Checkpoint)); result.State != StateFailed || !strings.Contains(result.Error, "fixture.txt:1") {
		t.Errorf("the gate after another secret in the same file = %s %q, want it to stop", result.State, result.Error)
	}
}

func TestAGateStopsASecretThatCameAfterTheAllowedPush(t *testing.T) {
	bare := seedRemote(t, "", "")
	steps := pushSteps(bare, "exit 99", runnerv1.Step{Name: "push", Run: "git push -q origin HEAD"}, runnerv1.Step{Name: "deploy", Run: "set -e\necho " + leakedToken + " > later.txt\n" + commitAll}, approveStep, runnerv1.Step{Name: "last", Run: "true"})
	request := resumeFrom("push", steps, heldWithASecret(t, bare))
	request.PushAllowedBy, request.PushAllowed = "leon", seenFindings
	if result, _ := run(t, request); result.State != StateFailed || !strings.Contains(result.Error, "later.txt:1") {
		t.Fatalf("the gate = %s %q, want it to stop at the secret that nobody allowed", result.State, result.Error)
	}
}

func TestASecretFromANewerMainNamesItsCommitAndTheRemedy(t *testing.T) {
	bare := seedRemote(t, "", "")
	newer := onNewerMain("echo " + leakedToken + " > fixture.txt")
	result, _ := run(t, stepsRequest(gateRepository{}.steps(bare, newer+"echo x > x\n"+commitAll+pullMain)...))
	commit := runTestGit(t, bare, "rev-parse", "main")
	if result.State != StateFailed || !strings.Contains(result.Error, "fixture.txt:1") || !strings.Contains(result.Error, commit[:7]) || !strings.Contains(result.Error, "checkout") {
		t.Errorf("the gate = %s %q, want it to name commit %s and the checkout step", result.State, result.Error, commit)
	}
	if strings.Contains(result.Error, leakedToken) {
		t.Errorf("the error %q shows the secret", result.Error)
	}

	bare = seedRemote(t, "", "")
	inCheckout := gateRepository{checkout: `git clone --quiet "$REMOTE" . && git switch --quiet -c "$TSUNE_BRANCH" && ` + strings.ReplaceAll(strings.TrimSpace(newer+pullMain), "\n", " && ")}
	if result, _ := run(t, stepsRequest(inCheckout.steps(bare, "echo x > x\n"+commitAll)...)); result.State != StateWaiting {
		t.Errorf("the gate after a merge in the checkout step = %s %q", result.State, result.Error)
	}
}

func gateAfterAllowedPush(t *testing.T, work string, findings ...string) runnerv1.Completion {
	t.Helper()
	bare := seedRemote(t, "", "")
	held, err := json.Marshal(runnerv1.PushHeld{Findings: findings})
	if err != nil {
		t.Fatal(err)
	}
	steps := func(work, push string) []runnerv1.Step {
		return pushSteps(bare, work, runnerv1.Step{Name: "push", Run: push}, approveStep, runnerv1.Step{Name: "last", Run: "true"})
	}
	first := runWithSecret(t, stepsRequest(steps(work, "short=$(git rev-parse --short=7 HEAD~1)\nsed \"s/COMMIT/$short/\" > \"$TSUNE_DIR/push-held.json\" <<'EOF'\n"+string(held)+"\nEOF\nexit 1")...))
	if first.PushHeld == nil {
		t.Fatalf("the held push = %s %q", first.State, first.Error)
	}
	if first.Checkpoint == nil {
		return first
	}
	request := resumeFrom("push", steps("exit 99", "true"), first.Checkpoint)
	request.PushAllowedBy, request.PushAllowed = "leon", first.PushHeld.Findings
	return runWithSecret(t, request)
}

func TestAPersonAllowsOnlyTheSecretsThatTheySaw(t *testing.T) {
	const two = addSecret + "echo " + leakedToken + " > other.txt\n" + commitAll
	for name, test := range map[string]struct {
		work, want string
		findings   []string
	}{
		"a finding about something else": {addSecret + "echo x > x\n" + commitAll, "fixture.txt:1", []string{"changes 900 files, over the limit of 300"}},
		"a finding about another secret": {two, "other.txt:1", seenFindings},
		"a second secret of the same kind in the same file": {
			addSecret + "echo ghp_" + strings.Repeat("b2", 18) + " >> fixture.txt\n" + commitAll, "fixture.txt", seenFindings,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := gateAfterAllowedPush(t, test.work, test.findings...)
			if result.State != StateFailed || !strings.Contains(result.Error, test.want) {
				t.Fatalf("the gate = %s %q, want it to stop at %s", result.State, result.Error, test.want)
			}
		})
	}
}

func TestAPersonAllowsEachSecretThatTheySaw(t *testing.T) {
	for name, test := range map[string]struct{ work, finding string }{
		"a line that a later commit moved": {
			addSecret + "printf 'a\\nb\\n' | cat - fixture.txt > t && mv t fixture.txt\n" + commitAll, "adds what looks like a GitHub token at fixture.txt:3",
		},
		"a line that a later commit removed": {
			addSecret + "echo x > fixture.txt\n" + commitAll, "adds what looks like a GitHub token at fixture.txt:1 in commit COMMIT",
		},
		"a commit message": {
			"echo x > x\ngit add x && git commit -qm 'Use " + leakedToken + "'\necho y > y\n" + commitAll, "has what looks like a GitHub token in the message of commit COMMIT",
		},
		"a value of the run": {
			"echo \"$MY_API_KEY\" > dev.env\n" + commitAll + "echo y > y\n" + commitAll, "adds what looks like the value of MY_API_KEY at dev.env:1",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if result := gateAfterAllowedPush(t, test.work, test.finding); result.State != StateWaiting {
				t.Fatalf("the gate = %s %q", result.State, result.Error)
			}
		})
	}
}
