package runner

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func writeScore(step, body string) runnerv1.Step {
	return runnerv1.Step{Name: step, Run: `printf '%s' '` + body + `' > "$JIDOKA_DIR/score.json"`}
}

func TestARunReportsTheScoreAndTheStepThatWroteItHoweverItEnds(t *testing.T) {
	want := &runnerv1.Score{Step: "score", Score: 4, Summary: "Small and tested."}
	scored := writeScore("score", `{"score":4,"summary":"Small and tested."}`)
	succeeded, _ := run(t, stepsRequest(scored, runnerv1.Step{Name: "after", Run: "true"}))
	if succeeded.State != StateSucceeded || !reflect.DeepEqual(succeeded.Score, want) {
		t.Fatalf("state = %s, score = %+v, want %+v", succeeded.State, succeeded.Score, want)
	}
	failed, _ := run(t, stepsRequest(scored, runnerv1.Step{Name: "after", Run: "exit 1"}))
	if failed.State != StateFailed || !reflect.DeepEqual(failed.Score, want) {
		t.Fatalf("a run that failed after its score: state = %s, score = %+v", failed.State, failed.Score)
	}
	again, _ := run(t, stepsRequest(scored, writeScore("second", `{"score":2,"summary":"Misses a case."}`)))
	if want := (&runnerv1.Score{Step: "second", Score: 2, Summary: "Misses a case."}); !reflect.DeepEqual(again.Score, want) {
		t.Fatalf("a run whose second step scored again reports %+v, want %+v", again.Score, want)
	}
	none, _ := run(t, stepsRequest(runnerv1.Step{Name: "test", Run: "true"}))
	if none.Score != nil {
		t.Fatalf("a run with no score.json reports %+v", none.Score)
	}
}

func TestAnInvalidScoreIsNotReportedAndDoesNotFailTheRun(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "score.json")
	if err := os.WriteFile(outside, []byte(`{"score":4,"summary":"S"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, step := range map[string]runnerv1.Step{
		"out of range": writeScore("score", `{"score":9,"summary":"S"}`),
		"not JSON":     writeScore("score", `4 out of 5`),
		"a link":       {Name: "score", Run: `ln -s '` + outside + `' "$JIDOKA_DIR/score.json"`},
		"too large":    {Name: "score", Run: `head -c 70000 /dev/zero > "$JIDOKA_DIR/score.json"`},
	} {
		t.Run(name, func(t *testing.T) {
			result, events := runWithForgeToken(t, stepsRequest(step, runnerv1.Step{Name: "after", Run: "true"}), "forge-token", "")
			if result.State != StateSucceeded || result.Score != nil {
				t.Fatalf("state = %s, score = %+v, want a run that succeeds with no score", result.State, result.Score)
			}
			// The log holds what the runner says after the step's own output.
			said := stepOutput(t, events, "score") + stepOutput(t, events, "after")
			if count := strings.Count(said, "the run reports no score"); count != 1 {
				t.Fatalf("the log says %d times why the run has no score, want once:\n%s", count, said)
			}
		})
	}
	valid := writeScore("score", `{"score":4,"summary":"S"}`)
	if result, _ := run(t, stepsRequest(valid, writeScore("broken", `{`))); result.Score != nil {
		t.Fatalf("a score that a later step broke is reported: %+v", result.Score)
	}
}

func TestAScoresSummaryHidesSecretsAndIsCut(t *testing.T) {
	const token = "forge-token-0123456789abcdef"
	request := stepsRequest(runnerv1.Step{Name: "score", Run: `printf '{"score":3,"summary":"%s %s"}' "$GH_TOKEN" "$(printf 'a%.0s' $(seq 5000))" > "$JIDOKA_DIR/score.json"`})
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{Request: request, Root: root, GitHubToken: token, Environment: []string{"PATH=" + os.Getenv("PATH")}, Home: filepath.Join(root, "home")})
	if err != nil {
		t.Fatal(err)
	}
	result := RunSteps(t.Context(), request, workspace, t.TempDir())
	if result.Score == nil || !strings.HasPrefix(result.Score.Summary, "*** aaa") || !strings.HasSuffix(result.Score.Summary, "a…") {
		t.Fatalf("score = %+v", result.Score)
	}
	if err := result.Score.Validate(); err != nil {
		t.Fatalf("the control plane would refuse the score: %v", err)
	}
}
