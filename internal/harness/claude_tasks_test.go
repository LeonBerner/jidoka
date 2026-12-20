package harness

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// backgroundStopped is a turn that starts a background subagent and ends
// before it does, after which Claude Code stops the subagent and exits 0.
func backgroundStopped(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "claude-background-stopped.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// withoutTaskEnd drops the lines that end the fixture's background task, as
// when Claude Code exits before it writes them.
func withoutTaskEnd(stream string) string {
	var kept []string
	for _, line := range strings.SplitAfter(stream, "\n") {
		if !strings.Contains(line, `"task_updated"`) && !strings.Contains(line, `"task_notification"`) {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "")
}

func TestFormatSaysWhenClaudeStopsBackgroundWorkItStarted(t *testing.T) {
	for name, stream := range map[string]string{
		"stopped":    backgroundStopped(t),
		"never ends": withoutTaskEnd(backgroundStopped(t)),
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			if _, err := Format(strings.NewReader(stream), &out, "/work", nil); err != nil {
				t.Fatal(err)
			}
			want := strings.Join([]string{
				"Claude Code started with claude-opus-5-5",
				"I'll implement the retry in a background subagent.",
				"▸ Start a background subagent: Implement the upload retry",
				"▸ Run sleep 600",
				"The subagent is working on it.",
				"Finished after 2 turns in 9s, $0.05",
				`Stopped: background subagent "Implement the upload retry" did not finish`,
				"",
			}, "\n")
			if out.String() != want {
				t.Fatalf("got:\n%s\nwant:\n%s", out.String(), want)
			}
		})
	}
}

// A background task that ends before the agent ends its turn is the agent's
// own: it finished, or it failed and the agent saw that.
func TestFormatLetsBackgroundWorkThatEndedPass(t *testing.T) {
	for _, test := range []struct{ name, patch, notification, line string }{
		{"completed", "completed", "completed", ""},
		{"failed", "failed", "failed", `  failed: background subagent "Implement the upload retry"` + "\n"},
		{"completed, with no notification", "completed", "", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			stream := strings.Replace(backgroundStopped(t), `"status":"killed"`, `"status":"`+test.patch+`"`, 1)
			if test.notification == "" {
				stream = strings.Replace(stream, `"subtype":"task_notification"`, `"subtype":"other"`, 1)
			}
			stream = strings.Replace(stream, `"status":"stopped"`, `"status":"`+test.notification+`"`, 1)
			code, usagePath := runFake(t, stream)
			log := readFile(t, filepath.Join(filepath.Dir(usagePath), "log"))
			if code != 0 || !strings.HasSuffix(log, "Finished after 2 turns in 9s, $0.05\n"+test.line) {
				t.Fatalf("code = %d, log:\n%s", code, log)
			}
		})
	}
}

// Claude Code can take another turn after a background task ends, so a
// stream can hold more than one result. The last one is the turn's usage.
func TestFormatKeepsTheLastResultsUsage(t *testing.T) {
	stream := strings.Replace(backgroundStopped(t), `"status":"killed"`, `"status":"completed"`, 1) +
		`{"type":"result","subtype":"success","is_error":false,"num_turns":3,"duration_ms":12000,"total_cost_usd":0.08,"usage":{"input_tokens":50,"output_tokens":30,"cache_creation_input_tokens":0,"cache_read_input_tokens":200}}` + "\n"
	stream = strings.Replace(stream, `"status":"stopped"`, `"status":"completed"`, 1)
	var out bytes.Buffer
	usage, err := Format(strings.NewReader(stream), &out, "/work", nil)
	if err != nil {
		t.Fatal(err)
	}
	if usage == nil || usage.Tokens != 280 || usage.Cost != 0.08 || !strings.HasSuffix(out.String(), "Finished after 3 turns in 12s, $0.08\n") {
		t.Fatalf("usage = %+v, log:\n%s", usage, out.String())
	}
}

// A step whose agent exits 0 after Claude Code stopped its background work
// fails, and usage.json still records the agent's end. Claude Code ran with
// no ceiling on its wait for background work.
func TestRunFailsAClaudeTurnWhoseBackgroundWorkWasStopped(t *testing.T) {
	code, usagePath := runFake(t, backgroundStopped(t))
	if code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	var usage Usage
	if err := json.Unmarshal([]byte(readFile(t, usagePath)), &usage); err != nil {
		t.Fatal(err)
	}
	if len(usage.Agents) != 1 || usage.Agents[0].EndedAt.IsZero() || usage.Tokens != 160 || usage.Cost != 0.05 {
		t.Fatalf("usage = %+v", usage)
	}
	if log := readFile(t, filepath.Join(filepath.Dir(usagePath), "log")); !strings.HasPrefix(log, "ceiling=0\n") || !strings.HasSuffix(log, "\nStopped: background subagent \"Implement the upload retry\" did not finish\n") {
		t.Fatalf("log:\n%s", log)
	}
}

// A shell command or monitor holds the run open until it ends, and Claude
// Code hands its end to the agent in another turn. One left over is noted and
// fails nothing, while it ended or still ran when the stream did. An example
// is a monitor that never fired after the tests it watched for ended.
func TestRunNotesALeftoverBackgroundCommandWithoutFailing(t *testing.T) {
	for _, test := range []struct{ name, taskType, kind string }{
		{"command", "local_bash", "command"},
		{"monitor", "local_monitor", "monitor"},
	} {
		for name, stream := range map[string]string{
			"stopped":    leftover(t, test.taskType),
			"never ends": withoutTaskEnd(leftover(t, test.taskType)),
		} {
			t.Run(test.name+", "+name, func(t *testing.T) {
				code, usagePath := runFake(t, stream)
				log := readFile(t, filepath.Join(filepath.Dir(usagePath), "log"))
				if code != 0 || !strings.HasSuffix(log, "\n  cut off: background "+test.kind+" \"Wait for go test to finish\"\n") {
					t.Fatalf("code = %d, log:\n%s", code, log)
				}
			})
		}
	}
}

// leftover is the fixture with its background subagent swapped for a task of
// taskType that watches the tests, which Claude Code stops after the turn.
func leftover(t *testing.T, taskType string) string {
	t.Helper()
	return strings.NewReplacer(
		`"task_type":"local_agent"`, `"task_type":"`+taskType+`"`,
		`"Implement the upload retry"`, `"Wait for go test to finish"`,
	).Replace(backgroundStopped(t))
}

// The agent stopped the task itself, with TaskStop, so its end is no surprise.
func TestFormatLetsTheAgentStopItsOwnBackgroundWork(t *testing.T) {
	stop := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_stop","name":"TaskStop","input":{"task_id":"a7f3c21"}}]},"parent_tool_use_id":null}` + "\n"
	stream := strings.Replace(backgroundStopped(t), `{"type":"result"`, stop+`{"type":"result"`, 1)
	if code, usagePath := runFake(t, stream); code != 0 {
		t.Fatalf("code = %d, log:\n%s", code, readFile(t, filepath.Join(filepath.Dir(usagePath), "log")))
	}
}

// runFake runs a fake claude that prints stream and exits 0, as an agent of
// a step. It returns the exit code and the step's usage file. The log is in
// the same directory.
func runFake(t *testing.T, stream string) (int, string) {
	t.Helper()
	dir := t.TempDir()
	streamPath, usagePath := filepath.Join(dir, "stream.jsonl"), filepath.Join(dir, UsageFile)
	if err := os.WriteFile(streamPath, []byte(stream), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(dir, "claude")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho \"ceiling=$CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS\" >&2\ncat \""+streamPath+"\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	log, err := os.Create(filepath.Join(dir, "log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	agent := Agent{Name: "implement", Harness: "claude", Program: fake, Prompt: "Implement."}
	noACP := func(name string) (string, error) { return "", os.ErrNotExist }
	code, err := agent.Run(t.Context(), "Rules.", "Fix it.", 0, log, log, usagePath, noACP)
	if err != nil {
		t.Fatal(err)
	}
	return code, usagePath
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
