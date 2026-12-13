package harness

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func readFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Claude Code stops background work it waited on too long after the last
// turn, and still exits 0. The log says what did not finish, and the usage
// names it so the run fails.
func TestFormatSaysWhenClaudeStoppedBackgroundWork(t *testing.T) {
	var out bytes.Buffer
	usage, err := Format(strings.NewReader(readFixture(t, "claude-background-stopped.jsonl")), &out, "/work")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"Claude Code started with claude-opus-5-5",
		"I'll implement the retry in the background.",
		ActionPrefix + "Start a background subagent: Implement the retry",
		ActionPrefix + "Run sleep 60",
		"The subagent is working on it.",
		"Finished after 2 turns in 9s, $0.05",
		`Stopped: background subagent "Implement the retry" did not finish`,
		"",
	}, "\n")
	if out.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out.String(), want)
	}
	if usage == nil || !slices.Equal(usage.Unfinished, []string{`background subagent "Implement the retry"`}) || usage.Tokens != 130 {
		t.Fatalf("usage = %+v", usage)
	}
}

// Background work that completes before the last result leaves the run
// done, and of several results the last one's usage counts.
func TestFormatKeepsTheLastResultOfARunThatWaitedForItsBackgroundWork(t *testing.T) {
	var out bytes.Buffer
	usage, err := Format(strings.NewReader(readFixture(t, "claude-background-completed.jsonl")), &out, "/work")
	if err != nil {
		t.Fatal(err)
	}
	if usage == nil || len(usage.Unfinished) != 0 || usage.Tokens != 280 || usage.Cost != 0.08 || *usage.Input != 240 || *usage.Output != 40 {
		t.Fatalf("usage = %+v", usage)
	}
	if !strings.HasSuffix(out.String(), "The retry is in and the tests pass.\nFinished after 3 turns in 1m10s, $0.08\n") || strings.Contains(out.String(), "Stopped") {
		t.Fatalf("got:\n%s", out.String())
	}
}

func TestFormatFollowsBackgroundTasks(t *testing.T) {
	const (
		agentCall       = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"c1","name":"Agent","input":{"description":"Fix the test"}}]}}`
		started         = `{"type":"system","subtype":"task_started","task_id":"t1","tool_use_id":"c1","description":"Fix the test","task_type":"local_agent","is_backgrounded":true}`
		startedInFront  = `{"type":"system","subtype":"task_started","task_id":"t1","tool_use_id":"c1","description":"Fix the test","task_type":"local_agent","is_backgrounded":false}`
		shellStarted    = `{"type":"system","subtype":"task_started","task_id":"b1","tool_use_id":"c2","description":"npm run dev","task_type":"local_bash","is_backgrounded":true}`
		stopped         = `{"type":"system","subtype":"task_notification","task_id":"t1","tool_use_id":"c1","status":"stopped"}`
		failed          = `{"type":"system","subtype":"task_notification","task_id":"t1","tool_use_id":"c1","status":"failed"}`
		completed       = `{"type":"system","subtype":"task_notification","task_id":"t1","tool_use_id":"c1","status":"completed"}`
		movedBack       = `{"type":"system","subtype":"task_updated","task_id":"t1","patch":{"is_backgrounded":true}}`
		killed          = `{"type":"system","subtype":"task_updated","task_id":"t1","patch":{"status":"killed"}}`
		answer          = `{"type":"assistant","message":{"content":[{"type":"text","text":"The subagent stopped, so I fixed it myself."}]},"parent_tool_use_id":null}`
		subagentMessage = `{"type":"assistant","message":{"content":[{"type":"text","text":"Still working."}]},"parent_tool_use_id":"c1"}`
		agentStops      = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"c3","name":"TaskStop","input":{"task_id":"t1"}}]}}`
		result          = `{"type":"result","subtype":"success","num_turns":1,"duration_ms":1000}`
	)
	for _, test := range []struct {
		name       string
		lines      []string
		unfinished []string
		log        string
	}{
		{"stopped after the last result", []string{agentCall, started, result, stopped}, []string{`background subagent "Fix the test"`}, `Stopped: background subagent "Fix the test" did not finish`},
		{"stopped before the result, with no turn after it", []string{agentCall, started, stopped, result}, []string{`background subagent "Fix the test"`}, "Stopped: "},
		{"stopped only by its update", []string{agentCall, started, result, killed}, []string{`background subagent "Fix the test"`}, "Stopped: "},
		{"stopped while a subagent talked", []string{agentCall, started, stopped, subagentMessage, result}, []string{`background subagent "Fix the test"`}, "Stopped: "},
		{"never ended", []string{agentCall, started, result}, []string{`background subagent "Fix the test"`}, "Stopped: "},
		{"a background shell that never ended", []string{shellStarted, result}, []string{`background shell command "npm run dev"`}, `Stopped: background shell command "npm run dev" did not finish`},
		{"moved to the background and stopped", []string{agentCall, startedInFront, movedBack, result, stopped}, []string{`background subagent "Fix the test"`}, `  moved to the background: subagent "Fix the test"`},
		{"stopped, and the agent took a turn after it", []string{agentCall, started, stopped, answer, result}, nil, ""},
		{"stopped by the agent", []string{agentCall, started, agentStops, result, stopped}, nil, ""},
		{"failed, which the agent handles", []string{agentCall, started, failed, result}, nil, `  failed: background subagent "Fix the test"`},
		{"completed", []string{agentCall, started, completed, result}, nil, ""},
		{"a subagent its call waited on", []string{agentCall, startedInFront, result}, nil, ""},
		{"ended by a notification no task started", []string{stopped, result}, nil, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			usage, err := Format(strings.NewReader(strings.Join(test.lines, "\n")+"\n"), &out, "")
			if err != nil {
				t.Fatal(err)
			}
			var unfinished []string
			if usage != nil {
				unfinished = usage.Unfinished
			}
			if !slices.Equal(unfinished, test.unfinished) {
				t.Errorf("unfinished = %q, want %q", unfinished, test.unfinished)
			}
			if test.log != "" && !strings.Contains(out.String(), test.log) {
				t.Errorf("log lacks %q:\n%s", test.log, out.String())
			}
			if test.unfinished == nil && strings.Contains(out.String(), "Stopped") {
				t.Errorf("log says something stopped:\n%s", out.String())
			}
		})
	}
}

// A run that asks for the background says so in its action.
func TestFormatNamesABackgroundSubagent(t *testing.T) {
	var out bytes.Buffer
	line := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"c1","name":"Agent","input":{"description":"Fix the test","run_in_background":true}},{"type":"tool_use","id":"c2","name":"Task","input":{"description":"Read the docs","run_in_background":false}}]}}`
	if _, err := Format(strings.NewReader(line+"\n"), &out, ""); err != nil {
		t.Fatal(err)
	}
	if want := ActionPrefix + "Start a background subagent: Fix the test\n" + ActionPrefix + "Start a subagent: Read the docs\n"; out.String() != want {
		t.Fatalf("got %q", out.String())
	}
}

// Claude Code exits 0 after it stops background work, but the step fails, and
// the agent's end is still recorded.
func TestRunFailsAnAgentWhoseBackgroundWorkWasStopped(t *testing.T) {
	usagePath := filepath.Join(t.TempDir(), UsageFile)
	recordAgent(usagePath, runnerv1.Agent{Name: "implement", Harness: "claude"}, steppingClock())
	fixture, err := filepath.Abs(filepath.Join("testdata", "claude-background-stopped.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	code, err := run(t.Context(), Format, []string{"sh", "-c", `cat "$0"; exit 0`, fixture}, nil, strings.NewReader(""), &out, io.Discard, usagePath, steppingClock())
	if err != nil || code != 1 {
		t.Fatalf("code = %d, err = %v", code, err)
	}
	if !strings.HasSuffix(out.String(), "Stopped: background subagent \"Implement the retry\" did not finish\n") {
		t.Fatalf("stdout = %q", out.String())
	}
	usage := readUsage(usagePath)
	if len(usage.Agents) != 1 || usage.Agents[0].EndedAt.IsZero() || usage.Tokens != 130 {
		t.Fatalf("usage = %+v", usage)
	}
	// The completed stream succeeds.
	fixture = strings.Replace(fixture, "stopped", "completed", 1)
	if code, err := run(t.Context(), Format, []string{"sh", "-c", `cat "$0"`, fixture}, nil, strings.NewReader(""), io.Discard, io.Discard, "", steppingClock()); err != nil || code != 0 {
		t.Fatalf("completed: code = %d, err = %v", code, err)
	}
}

// The command's environment adds to the runner's.
func TestRunAddsTheCommandsEnvironment(t *testing.T) {
	t.Setenv("JIDOKA_RUNNER_VARIABLE", "kept")
	var out bytes.Buffer
	code, err := run(t.Context(), Format, []string{"sh", "-c", `echo "$JIDOKA_RUNNER_VARIABLE $CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS"`}, claudeEnv, strings.NewReader(""), &out, io.Discard, "", steppingClock())
	if err != nil || code != 0 || out.String() != "kept 0\n" {
		t.Fatalf("code = %d, err = %v, stdout = %q", code, err, out.String())
	}
}
