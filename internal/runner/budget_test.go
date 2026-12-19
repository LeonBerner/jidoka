package runner

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// spend is a step that reports spending tokens tokens and usd dollars, as
// jidoka agent would.
func spend(tokens int, usd string) string {
	return `printf '{"tokens":` + strconv.Itoa(tokens) + `,"cost":` + usd + `}' > "$JIDOKA_DIR/usage.json"`
}

func tokensBudget(tokens int64) *runnerv1.Budget { return &runnerv1.Budget{Tokens: &tokens} }

// A step that spends past its own budget fails the run there, even though its
// command succeeded, and the run keeps a checkpoint to carry on from.
func TestAStepPastItsBudgetFailsTheRunWithACheckpoint(t *testing.T) {
	bare := initBareRemote(t)
	request := stepsRequest(
		runnerv1.Step{Name: "checkout", Run: checkoutScript(bare)},
		runnerv1.Step{Name: "implement", Run: "echo work > work.txt; " + spend(600, "0.1"), Budget: tokensBudget(500)},
		runnerv1.Step{Name: "publish", Run: `touch "$JIDOKA_DIR/../published"`},
	)
	result, workspace := run(t, request)
	want := &runnerv1.OverBudget{Scope: runnerv1.ScopeStep, Unit: runnerv1.UnitTokens, Limit: 500, Spent: 600, Step: "implement"}
	if result.State != StateFailed || result.FailedStep != "implement" || !reflect.DeepEqual(result.OverBudget, want) {
		t.Fatalf("result = %+v, over budget %+v", result, result.OverBudget)
	}
	if result.Checkpoint == nil || result.Checkpoint.FailedStep != "implement" {
		t.Fatalf("checkpoint = %+v", result.Checkpoint)
	}
	if !strings.Contains(result.Error, "over budget: spent 600 tokens of 500 tokens") {
		t.Fatalf("error = %q", result.Error)
	}
	if _, err := os.Stat(filepath.Join(workspace.Control, "..", "published")); err == nil {
		t.Fatal("the step after the one over budget ran")
	}
}

// The run's budget holds across its steps: the step that takes the run past
// it fails, though each step alone is within its own.
func TestTheStepThatTakesTheRunPastItsBudgetFailsIt(t *testing.T) {
	usd := 1.0
	request := stepsRequest(
		runnerv1.Step{Name: "plan", Run: spend(100, "0.6")},
		runnerv1.Step{Name: "implement", Run: spend(100, "0.6")},
	)
	request.Budget = &runnerv1.Budget{USD: &usd}
	result, _ := run(t, request)
	want := &runnerv1.OverBudget{Scope: runnerv1.ScopeJob, Unit: runnerv1.UnitUSD, Limit: 1, Spent: 1.2, Step: "implement"}
	if result.State != StateFailed || result.FailedStep != "implement" || result.OverBudget == nil || result.OverBudget.Scope != want.Scope || result.OverBudget.Step != want.Step || result.OverBudget.Unit != want.Unit {
		t.Fatalf("result = %+v, over budget %+v", result, result.OverBudget)
	}
}

func TestARunWithinItsBudgetIsUntouched(t *testing.T) {
	request := stepsRequest(runnerv1.Step{Name: "implement", Run: spend(400, "0.1"), Budget: tokensBudget(500)})
	request.Budget = tokensBudget(1000)
	if result, _ := run(t, request); result.State != StateSucceeded || result.OverBudget != nil {
		t.Fatalf("result = %+v", result)
	}
}

// A step is told the smaller of its own budget and what the run has left, and
// a step with neither is told nothing, whatever the runner's environment says.
func TestJidokaBudgetIsTheSmallerOfTheTwoCaps(t *testing.T) {
	const record = `echo "$JIDOKA_BUDGET" >> "$JIDOKA_DIR/../seen"; `
	request := stepsRequest(
		runnerv1.Step{Name: "plan", Run: record + spend(300, "0")},
		runnerv1.Step{Name: "implement", Run: record, Budget: tokensBudget(500)},
		runnerv1.Step{Name: "review", Run: record, Budget: tokensBudget(900)},
	)
	request.Budget = tokensBudget(1000)
	if result, workspace := run(t, request); result.State != StateSucceeded {
		t.Fatalf("result = %+v", result)
	} else {
		seen, _ := os.ReadFile(filepath.Join(workspace.Control, "..", "seen"))
		if want := `{"tokens":1000}` + "\n" + `{"tokens":500}` + "\n" + `{"tokens":700}` + "\n"; string(seen) != want {
			t.Fatalf("steps saw\n%s\nwant\n%s", seen, want)
		}
	}

	request = stepsRequest(runnerv1.Step{Name: "plan", Run: record})
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{
		Request: request, Root: root, GitHubToken: "token", Home: filepath.Join(root, "home"),
		Environment: []string{"PATH=" + os.Getenv("PATH"), runnerv1.BudgetEnv + `={"tokens":1}`},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result := RunSteps(t.Context(), request, workspace, t.TempDir()); result.State != StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	if seen, _ := os.ReadFile(filepath.Join(workspace.Control, "..", "seen")); string(seen) != "\n" {
		t.Fatalf("an uncapped step saw %q", seen)
	}
}
