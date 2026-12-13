package harness

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// readStream reads a Claude Code stream from testdata.
func readStream(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// fakeClaude is a command that prints stream to its stdout and exits 0, as
// claude --print does when it stops background work at its ceiling.
func fakeClaude(t *testing.T, stream string) []string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stream.jsonl")
	if err := os.WriteFile(path, []byte(stream), 0o600); err != nil {
		t.Fatal(err)
	}
	return []string{"sh", "-c", `cat "$1"; echo 'Background tasks still running 10m after the last turn; stopping them.' >&2`, "claude", path}
}

// When Claude Code stops a background subagent after the agent's last turn,
// the agent did not finish its work, though claude exits 0: the step fails
// and its log says what did not finish.
func TestRunFailsAClaudeStepWhoseBackgroundWorkWasStopped(t *testing.T) {
	usagePath := filepath.Join(t.TempDir(), UsageFile)
	recordAgent(usagePath, runnerv1.Agent{Name: "implement", Harness: "claude"}, steppingClock())
	var out, errs bytes.Buffer
	code, err := Run(t.Context(), Format, fakeClaude(t, readStream(t, "claude-background-stopped.jsonl")), strings.NewReader(""), &out, &errs, usagePath)
	if err != nil || code != 1 {
		t.Fatalf("code = %d, err = %v", code, err)
	}
	want := strings.Join([]string{
		"Claude Code started with claude-haiku-5-5",
		ActionPrefix + "Start a background subagent: Implement the retry",
		ActionPrefix + "Run sleep 60",
		"started",
		"Finished after 2 turns in 6s, $0.01",
		`Stopped: background subagent "Implement the retry" did not finish`,
		"",
	}, "\n")
	if out.String() != want {
		t.Errorf("stdout =\n%s\nwant\n%s", out.String(), want)
	}
	// The agent still ended, with what it spent.
	usage := readUsage(usagePath)
	if len(usage.Agents) != 1 || usage.Agents[0].EndedAt.IsZero() || usage.Tokens != 2352 || usage.Cost != 0.0123 {
		t.Errorf("usage = %+v", usage)
	}
}

// A background subagent that ends before the agent's last turn is work the
// agent waited for. Each result says the session so far, so the last one's
// usage is the agent's.
func TestFormatPassesAClaudeStepWhoseBackgroundWorkCompleted(t *testing.T) {
	var out bytes.Buffer
	code, err := Run(t.Context(), Format, fakeClaude(t, readStream(t, "claude-background-completed.jsonl")), strings.NewReader(""), &out, &bytes.Buffer{}, "")
	if err != nil || code != 0 {
		t.Fatalf("code = %d, err = %v, stdout = %s", code, err, out.String())
	}
	usage, err := Format(strings.NewReader(readStream(t, "claude-background-completed.jsonl")), &out, "/work")
	if err != nil || usage == nil || usage.Tokens != 4380 || usage.Cost != 0.02 || *usage.Input != 4320 || *usage.Output != 60 {
		t.Fatalf("usage = %+v, err = %v", usage, err)
	}
	if strings.Contains(out.String(), "Stopped") {
		t.Errorf("a finished step said it stopped:\n%s", out.String())
	}
}

// What the formatter makes of the tasks Claude Code reports, one stream each.
func TestFormatTellsBackgroundWorkThatDidNotFinishFromWorkThatDid(t *testing.T) {
	const (
		agentCall = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Agent","input":{"description":"Implement it"}}]}}`
		started   = `{"type":"system","subtype":"task_started","task_id":"k1","tool_use_id":"t1","description":"Implement it","task_type":"local_agent","is_backgrounded":true}`
		result    = `{"type":"result","subtype":"success","num_turns":1,"duration_ms":1000}`
		finished  = "Finished after 1 turns in 1s"
		launched  = ActionPrefix + "Start a background subagent: Implement it"
	)
	ended := func(status string) string {
		return `{"type":"system","subtype":"task_notification","task_id":"k1","tool_use_id":"t1","status":"` + status + `","summary":"Implement it"}`
	}
	for _, test := range []struct {
		name   string
		stream []string
		want   []string
	}{
		{
			"a subagent that never ended",
			[]string{agentCall, started, result},
			[]string{launched, finished, `Stopped: background subagent "Implement it" did not finish`},
		},
		{
			// The agent stopped it itself, and went on with its turn.
			"a subagent stopped before the last turn",
			[]string{agentCall, started, ended("stopped"), result},
			[]string{launched, finished},
		},
		{
			"a subagent that failed",
			[]string{agentCall, started, ended("failed"), result},
			[]string{launched, `  failed: background subagent "Implement it"`, finished},
		},
		{
			"a foreground subagent",
			[]string{agentCall, strings.Replace(started, "true", "false", 1), result},
			[]string{ActionPrefix + "Start a subagent: Implement it", finished},
		},
		{
			"a subagent the agent asked to run in the background",
			[]string{strings.Replace(agentCall, `{"description"`, `{"run_in_background":true,"description"`, 1), result},
			[]string{launched, finished},
		},
		{
			"a subagent moved to the background",
			[]string{agentCall, strings.Replace(started, "true", "false", 1), `{"type":"system","subtype":"task_updated","task_id":"k1","patch":{"is_backgrounded":true}}`, result},
			[]string{ActionPrefix + "Start a subagent: Implement it", finished, `Stopped: background subagent "Implement it" did not finish`},
		},
		{
			"a shell that left the background with its process",
			[]string{
				`{"type":"system","subtype":"task_started","task_id":"b1","description":"npm run dev","task_type":"local_bash","is_backgrounded":true}`,
				`{"type":"system","subtype":"background_tasks_changed","tasks":[]}`,
				result,
			},
			[]string{finished},
		},
		{
			"an ambient task",
			[]string{`{"type":"system","subtype":"task_started","task_id":"m1","description":"memory","task_type":"post_turn_memory","is_backgrounded":true,"ambient":true}`, result},
			[]string{finished},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			code, err := Run(t.Context(), Format, fakeClaude(t, strings.Join(test.stream, "\n")+"\n"), strings.NewReader(""), &out, &bytes.Buffer{}, "")
			wantCode := 0
			if strings.HasPrefix(test.want[len(test.want)-1], "Stopped") {
				wantCode = 1
			}
			if err != nil || code != wantCode {
				t.Errorf("code = %d, err = %v, want %d", code, err, wantCode)
			}
			if want := strings.Join(test.want, "\n") + "\n"; out.String() != want {
				t.Errorf("stdout =\n%s\nwant\n%s", out.String(), want)
			}
		})
	}
}
