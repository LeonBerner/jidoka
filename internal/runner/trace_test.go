package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

const stepTraceParent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

// What an agent left in usage.json, its times, token split and tool calls,
// reaches the step's result as it was written.
func TestAStepReportsWhatItsAgentsDid(t *testing.T) {
	usage := `{"tokens":150,"cost":0.1,"agents":[{"name":"implement","harness":"claude","started_at":"2026-12-07T09:00:00Z","ended_at":"2026-12-07T09:05:00Z","input_tokens":120,"output_tokens":30,"tools":[{"name":"Bash","started_at":"2026-12-07T09:01:00Z","ended_at":"2026-12-07T09:02:00Z","failed":true}],"tools_dropped":2}]}`
	result, _ := run(t, stepsRequest(runnerv1.Step{Name: "implement", Run: `printf '%s' '` + usage + `' > "$JIDOKA_DIR/usage.json"`}))
	if result.State != StateSucceeded || len(result.Stages) != 1 || len(result.Stages[0].Agents) != 1 {
		t.Fatalf("result = %+v", result)
	}
	start := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	input, output := int64(120), int64(30)
	want := runnerv1.Agent{
		Name: "implement", Harness: "claude",
		StartedAt: start, EndedAt: start.Add(5 * time.Minute),
		InputTokens: &input, OutputTokens: &output,
		Tools:        []runnerv1.ToolCall{{Name: "Bash", StartedAt: start.Add(time.Minute), EndedAt: start.Add(2 * time.Minute), Failed: true}},
		ToolsDropped: 2,
	}
	if got := result.Stages[0].Agents[0]; !reflect.DeepEqual(got, want) {
		t.Fatalf("agent = %+v\nwant   %+v", got, want)
	}
}

// An agent that called many tools writes a usage.json past the 64 KiB a control file may
// hold. The step still reports its tokens, cost and agents.
func TestAStepWithManyToolCallsKeepsItsUsage(t *testing.T) {
	start := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	agent := func(name string) runnerv1.Agent {
		agent := runnerv1.Agent{Name: name, Harness: "claude", StartedAt: start}
		for range 400 {
			agent.Tools = append(agent.Tools, runnerv1.ToolCall{Name: "mcp__plugin_name__a_tool_with_a_long_name", StartedAt: start, EndedAt: start.Add(time.Second)})
		}
		return agent
	}
	body, err := json.Marshal(map[string]any{"tokens": 900, "cost": 1.5, "agents": []runnerv1.Agent{agent("plan"), agent("build")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(body) <= runnerv1.MaxControlFileBytes {
		t.Fatalf("usage.json is %d bytes, the test needs more than %d", len(body), runnerv1.MaxControlFileBytes)
	}
	usage := filepath.Join(t.TempDir(), "usage.json")
	if err := os.WriteFile(usage, body, 0o600); err != nil {
		t.Fatal(err)
	}
	result, _ := run(t, stepsRequest(runnerv1.Step{Name: "agents", Run: `cp '` + usage + `' "$JIDOKA_DIR/usage.json"`}))
	stage := result.Stages[0]
	if stage.Tokens == nil || *stage.Tokens != 900 || stage.Cost == nil || *stage.Cost != 1.5 {
		t.Fatalf("usage = %+v", stage)
	}
	if len(stage.Agents) != 2 || len(stage.Agents[0].Tools) != 400 || len(stage.Agents[1].Tools) != 400 {
		t.Fatalf("agents = %d", len(stage.Agents))
	}
}

// Agents that cannot be read do not take the step's tokens and cost with them.
func TestAStepKeepsItsTotalsWhenItsAgentsCannotBeRead(t *testing.T) {
	result, _ := run(t, stepsRequest(runnerv1.Step{Name: "agents", Run: `printf '{"tokens":40,"cost":0.05,"agents":[{"name":7}]}' > "$JIDOKA_DIR/usage.json"`}))
	stage := result.Stages[0]
	if stage.Tokens == nil || *stage.Tokens != 40 || stage.Cost == nil || *stage.Cost != 0.05 || stage.Agents != nil {
		t.Fatalf("stage = %+v", stage)
	}
}

// A step gets TRACEPARENT only when the control plane sent one, and an
// inherited value never reaches a step that has none. Each step that ran says
// when it started, and a step that was skipped says nothing.
func TestAStepGetsItsTraceParentAndReportsWhenItStarted(t *testing.T) {
	show := `printf '%s\n' "$TRACEPARENT" >> trace.log`
	request := stepsRequest(
		runnerv1.Step{Name: "traced", Run: show, TraceParent: stepTraceParent},
		runnerv1.Step{Name: "untraced", Run: show},
		runnerv1.Step{Name: "broken", Run: "exit 1"},
		runnerv1.Step{Name: "skipped", Run: show},
	)
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{
		Request:     request,
		Root:        root,
		GitHubToken: "token",
		Environment: []string{"PATH=" + os.Getenv("PATH"), "TRACEPARENT=inherited"},
		Home:        filepath.Join(root, "home"),
	})
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now().Add(-time.Second)
	result := RunSteps(t.Context(), request, workspace, t.TempDir())
	after := time.Now().Add(time.Second)
	if result.State != StateFailed || len(result.Stages) != 4 {
		t.Fatalf("result = %+v", result)
	}
	got, err := os.ReadFile(filepath.Join(workspace.Directory, "trace.log"))
	if err != nil {
		t.Fatal(err)
	}
	if want := stepTraceParent + "\n\n"; string(got) != want {
		t.Fatalf("trace.log = %q, want %q", got, want)
	}
	for _, stage := range result.Stages[:3] {
		if stage.StartedAt.Before(before) || stage.StartedAt.After(after) {
			t.Errorf("%s started at %v, want within [%v, %v]", stage.Name, stage.StartedAt, before, after)
		}
	}
	if skipped := result.Stages[3]; skipped.State != runnerv1.StageSkipped || !skipped.StartedAt.IsZero() {
		t.Errorf("skipped step = %+v", skipped)
	}
}
