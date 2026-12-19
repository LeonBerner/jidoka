package runner

import (
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func linkedRequest(runID string, steps ...runnerv1.Step) runnerv1.RunRequest {
	return runnerv1.RunRequest{
		RunID:         runID,
		JobID:         "j_home",
		Pipeline:      "plan",
		Branch:        "jidoka/j_home",
		Prompt:        "Add a currency field everywhere",
		TimeoutMillis: 30_000,
		GitName:       "bot",
		GitEmail:      "bot@example.com",
		Steps:         steps,
	}
}

func runLinked(t *testing.T, request runnerv1.RunRequest) RunResult {
	t.Helper()
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{Request: request, Root: root, Home: filepath.Join(root, "home")})
	if err != nil {
		t.Fatal(err)
	}
	return RunSteps(t.Context(), request, workspace, t.TempDir())
}

var startWork = runnerv1.Step{Name: "start-work", Trigger: &runnerv1.Trigger{From: "jobs.json", Pipelines: []string{"default"}, Max: 2}}

// The plan writes jobs.json before a gate. The run that resumes after the gate
// starts in a new workspace, and the trigger still reads the plan.
func TestATriggerReadsTheJobsAPlanWroteBeforeAGate(t *testing.T) {
	plan := runnerv1.Step{Name: "plan", Run: `cat > "$JIDOKA_DIR/jobs.json" <<'EOF'
[{"repo": "acme/payments-api", "title": "Return the currency", "prompt": "Add currency to GET /prices."},
 {"repo": "acme/storefront", "prompt": "Show the currency.", "pipeline": "default"}]
EOF`}
	steps := []runnerv1.Step{plan, {Name: "approve", Gate: &runnerv1.Gate{Message: "Start these jobs?"}}, startWork}
	paused := runLinked(t, linkedRequest("run_0123456789abcdef01234567", steps...))
	if paused.State != StateWaiting || paused.Checkpoint == nil {
		t.Fatalf("paused = %s (%s), checkpoint %v", paused.State, paused.Error, paused.Checkpoint != nil)
	}
	if paused.Checkpoint.ControlFiles["jobs.json"] == "" {
		t.Fatalf("the checkpoint keeps %v, not jobs.json", paused.Checkpoint.ControlFiles)
	}

	resumed := linkedRequest("run_fedcba9876543210fedcba98", steps...)
	resumed.ResumeFromStep, resumed.Checkpoint = "start-work", paused.Checkpoint
	result := runLinked(t, resumed)
	if result.State != StateSucceeded {
		t.Fatalf("resumed = %s: %s", result.State, result.Error)
	}
	if len(result.Triggers) != 1 {
		t.Fatalf("triggers = %+v", result.Triggers)
	}
	got := result.Triggers[0]
	if got.Step != "start-work" || got.Pipeline != "" || len(got.Jobs) != 2 || got.Jobs[0].Repo != "acme/payments-api" || got.Jobs[0].Title != "Return the currency" || got.Jobs[1].Pipeline != "default" {
		t.Fatalf("trigger = %+v", got)
	}
}

func TestATriggerWithAnEmptyListPassesAndStartsNothing(t *testing.T) {
	result := runLinked(t, linkedRequest("run_0123456789abcdef01234567", runnerv1.Step{Name: "plan", Run: `echo '[]' > "$JIDOKA_DIR/jobs.json"`}, startWork))
	if result.State != StateSucceeded {
		t.Fatalf("state = %s: %s", result.State, result.Error)
	}
	if len(result.Triggers) != 1 || len(result.Triggers[0].Jobs) != 0 {
		t.Fatalf("triggers = %+v, want the step with no jobs", result.Triggers)
	}
}

func TestATriggerFailsOnAFileItCannotUse(t *testing.T) {
	for name, test := range map[string]struct{ plan, want string }{
		"missing":   {`true`, "no step wrote jobs.json"},
		"not JSON":  {`echo 'acme/a' > "$JIDOKA_DIR/jobs.json"`, "not a JSON array"},
		"too many":  {`echo '[{"repo":"a/a","prompt":"x"},{"repo":"a/b","prompt":"x"},{"repo":"a/c","prompt":"x"}]' > "$JIDOKA_DIR/jobs.json"`, "at most 2"},
		"a symlink": {`ln -s /etc/passwd "$JIDOKA_DIR/jobs.json"`, "not a regular file"},
	} {
		t.Run(name, func(t *testing.T) {
			steps := []runnerv1.Step{{Name: "plan", Run: test.plan}, startWork, {Name: "after", Run: "true"}}
			result := runLinked(t, linkedRequest("run_0123456789abcdef01234567", steps...))
			if result.State != StateFailed || result.FailedStep != "start-work" || !strings.Contains(result.Error, test.want) {
				t.Fatalf("result = %s at %q: %s, want failed at start-work saying %q", result.State, result.FailedStep, result.Error, test.want)
			}
			if len(result.Triggers) != 0 || result.Stages[2].State != runnerv1.StageSkipped {
				t.Fatalf("triggers %+v, stages %+v", result.Triggers, result.Stages)
			}
		})
	}
}

func TestATriggerPrintsTheJobsThatStartLaterUnderTheirParent(t *testing.T) {
	got := linkedIntent("jobs.json", []runnerv1.LinkedJob{{
		Repo: "acme/payments-api", Title: "Return the currency",
		OnPR:    []runnerv1.LinkedJob{{Repo: "acme/mobile"}},
		OnMerge: []runnerv1.LinkedJob{{Repo: "acme/storefront", Pipeline: "careful", OnMerge: []runnerv1.LinkedJob{{Repo: "acme/docs"}}}},
	}})
	want := `Start 4 linked jobs from jobs.json:
- acme/payments-api: Return the currency
  when its pull request opens:
  - acme/mobile
  when its pull request merges:
  - acme/storefront (careful)
    when its pull request merges:
    - acme/docs`
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}
