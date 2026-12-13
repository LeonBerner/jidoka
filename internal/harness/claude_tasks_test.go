package harness

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Claude Code stops a background subagent the agent left running when its
// turn ended, and exits 0. The log says what did not finish, and the usage
// says the agent's work is unfinished, which fails the step.
func TestFormatStopsOnBackgroundWorkClaudeCodeStopped(t *testing.T) {
	var out bytes.Buffer
	usage, err := Format(strings.NewReader(fixture(t, "claude-background-stopped.jsonl")), &out, "/work")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"Claude Code started with claude-opus-5-5",
		"I'll hand the change to a subagent.",
		ActionPrefix + "Start a background subagent: Implement the retry",
		"The subagent is implementing the retry.",
		"Finished after 2 turns in 12s, $0.05",
		ActionPrefix + "Run sleep 600",
		`Stopped: background subagent "Implement the retry" did not finish`,
		"",
	}, "\n")
	if out.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out.String(), want)
	}
	if usage == nil || !slices.Equal(usage.Unfinished, []string{`background subagent "Implement the retry"`}) || usage.Tokens != 100 {
		t.Fatalf("usage = %+v", usage)
	}
}

// A background subagent that finishes wakes the agent for one more turn, so
// the stream has two results. The step succeeds with the last one's usage.
func TestFormatKeepsTheLastResultOfABackgroundSubagentThatFinished(t *testing.T) {
	var out bytes.Buffer
	usage, err := Format(strings.NewReader(fixture(t, "claude-background-completed.jsonl")), &out, "/work")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out.String(), "The retry is in and the tests pass.\nFinished after 3 turns in 30s, $0.12\n") {
		t.Fatalf("got:\n%s", out.String())
	}
	if usage == nil || len(usage.Unfinished) != 0 || usage.Tokens != 1000 || usage.Cost != 0.12 || *usage.Input != 800 || *usage.Output != 200 {
		t.Fatalf("usage = %+v", usage)
	}
}

const (
	claudeInit   = `{"type":"system","subtype":"init","model":"claude-opus-5-5"}`
	claudeResult = `{"type":"result","subtype":"success","num_turns":1,"duration_ms":1000,"usage":{"input_tokens":1}}`
)

// claudeCall is an assistant message of the main conversation, or of the
// subagent of the call parent, that makes one tool call.
func claudeCall(parent, id, name, input string) string {
	if parent == "" {
		parent = "null"
	} else {
		parent = `"` + parent + `"`
	}
	return `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"` + id + `","name":"` + name + `","input":` + input + `}]},"parent_tool_use_id":` + parent + `}`
}

func taskEvent(subtype, fields string) string {
	return `{"type":"system","subtype":"` + subtype + `",` + fields + `}`
}

// Only background work of the main conversation that Claude Code stopped, or
// that never ended, with no turn of the agent after it, is unfinished.
func TestFormatFindsBackgroundWorkThatDidNotFinish(t *testing.T) {
	agent := claudeCall("", "c1", "Agent", `{"description":"Write tests","run_in_background":true}`)
	started := taskEvent("task_started", `"task_id":"t1","tool_use_id":"c1","description":"Write tests","task_type":"local_agent","is_backgrounded":true`)
	for _, test := range []struct {
		name   string
		events []string
		want   []string
		lines  []string
	}{
		{"never ended", []string{agent, started, claudeResult}, []string{`background subagent "Write tests"`}, nil},
		{"failed", []string{agent, started, taskEvent("task_notification", `"task_id":"t1","status":"failed"`), claudeResult}, nil, []string{`  failed: background subagent "Write tests"`}},
		{"stopped by the agent", []string{agent, started, claudeCall("", "c2", "TaskStop", `{"task_id":"t1"}`), claudeResult, taskEvent("task_notification", `"task_id":"t1","status":"stopped"`)}, nil, nil},
		{"stopped while the agent goes on", []string{agent, started, taskEvent("task_notification", `"task_id":"t1","status":"stopped"`), claudeCall("", "c2", "Read", `{"file_path":"/work/a.go"}`), claudeResult}, nil, nil},
		{"a command of a subagent", []string{
			claudeCall("c1", "c2", "Bash", `{"command":"npm run dev","run_in_background":true}`),
			taskEvent("task_started", `"task_id":"t2","tool_use_id":"c2","description":"npm run dev","task_type":"local_bash","is_backgrounded":true`),
			claudeResult,
		}, nil, nil},
		{"a foreground subagent", []string{
			claudeCall("", "c1", "Agent", `{"description":"Write tests"}`),
			taskEvent("task_started", `"task_id":"t1","tool_use_id":"c1","description":"Write tests","task_type":"local_agent","is_backgrounded":false`),
			claudeResult,
		}, nil, nil},
		{"a command moved to the background", []string{
			claudeCall("", "c1", "Bash", `{"command":"go test ./..."}`),
			taskEvent("task_started", `"task_id":"t1","tool_use_id":"c1","description":"go test ./...","task_type":"local_bash","is_backgrounded":false`),
			taskEvent("task_updated", `"task_id":"t1","patch":{"is_backgrounded":true}`),
			claudeResult,
			taskEvent("task_updated", `"task_id":"t1","patch":{"status":"killed"}`),
			taskEvent("task_notification", `"task_id":"t1","status":"stopped"`),
		}, []string{`background command "go test ./..."`}, []string{`  moved to the background: command "go test ./..."`}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			usage, err := Format(strings.NewReader(claudeInit+"\n"+strings.Join(test.events, "\n")+"\n"), &out, "/work")
			if err != nil || usage == nil {
				t.Fatalf("usage = %v, err = %v", usage, err)
			}
			if !slices.Equal(usage.Unfinished, test.want) {
				t.Errorf("unfinished = %q, want %q", usage.Unfinished, test.want)
			}
			lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
			for _, line := range test.lines {
				if !slices.Contains(lines, line) {
					t.Errorf("no line %q in:\n%s", line, out.String())
				}
			}
			for _, work := range test.want {
				if !slices.Contains(lines, "Stopped: "+work+" did not finish") {
					t.Errorf("no Stopped line for %s in:\n%s", work, out.String())
				}
			}
			if len(test.want) == 0 && strings.Contains(out.String(), "Stopped") {
				t.Errorf("a step that finished says it stopped:\n%s", out.String())
			}
		})
	}
}

// A Claude Code that exits 0 after stopping the agent's background work fails
// the step, and the usage file still records the agent's end.
func TestRunFailsWhenClaudeCodeStoppedBackgroundWork(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\ncat " + filepath.Join(must(filepath.Abs("testdata")), "claude-background-stopped.jsonl") + "\necho 'Background tasks still running 10m after the last turn; stopping them.' >&2\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	usagePath := filepath.Join(t.TempDir(), UsageFile)
	recordAgent(usagePath, runnerv1.Agent{Name: "implement", Harness: "claude"}, func() time.Time { return clockStart })
	var stdout, stderr bytes.Buffer
	code, err := run(t.Context(), Format, []string{filepath.Join(bin, "claude")}, nil, strings.NewReader(""), &stdout, &stderr, usagePath, func() time.Time { return clockStart.Add(time.Minute) })
	if err != nil || code != 1 {
		t.Fatalf("code = %d, err = %v", code, err)
	}
	if !strings.HasSuffix(stdout.String(), "\nStopped: background subagent \"Implement the retry\" did not finish\n") {
		t.Errorf("stdout = %q", stdout.String())
	}
	usage := readUsage(usagePath)
	if len(usage.Agents) != 1 || !usage.Agents[0].EndedAt.Equal(clockStart.Add(time.Minute)) || usage.Tokens != 100 || usage.Cost != 0.05 {
		t.Errorf("usage = %+v", usage)
	}
}

// Claude Code gets its environment on top of the runner's.
func TestRunAddsTheHarnessEnvironment(t *testing.T) {
	t.Setenv("JIDOKA_RUNNER_VAR", "kept")
	var stdout bytes.Buffer
	code, err := run(t.Context(), Format, []string{"sh", "-c", `echo "$JIDOKA_RUNNER_VAR $CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS"`}, claudeEnv, strings.NewReader(""), &stdout, &bytes.Buffer{}, "", time.Now)
	if err != nil || code != 0 || stdout.String() != "kept 0\n" {
		t.Fatalf("code = %d, err = %v, stdout = %q", code, err, stdout.String())
	}
}

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}
