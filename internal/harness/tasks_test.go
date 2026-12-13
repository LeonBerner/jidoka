package harness

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

// A background subagent that Claude Code stopped after the agent's last turn
// did not finish, so the run fails though Claude Code would exit 0. The last
// result still reports the usage.
func TestFormatFailsARunWhoseBackgroundSubagentWasStopped(t *testing.T) {
	var out bytes.Buffer
	usage, err := Format(strings.NewReader(fixture(t, "claude-background-stopped.jsonl")), &out, "/work")
	if !errors.Is(err, errUnfinished) || !strings.Contains(err.Error(), `background subagent "Implement the retry"`) {
		t.Fatalf("err = %v", err)
	}
	want := strings.Join([]string{
		"Claude Code started with claude-haiku-5-5",
		ActionPrefix + "Start a background subagent: Implement the retry",
		ActionPrefix + "Run sleep 60",
		"Started.",
		"Finished after 2 turns in 6s, $0.01",
		`Stopped: background subagent "Implement the retry" did not finish`,
	}, "\n") + "\n"
	if out.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out.String(), want)
	}
	if usage == nil || usage.Tokens != 100 || usage.Cost != 0.0123 {
		t.Fatalf("usage = %+v", usage)
	}
}

// A background subagent that ends before the last result finished, and the
// last of the results is the run's summary and usage.
func TestFormatKeepsTheLastResultOfARunWhoseBackgroundWorkFinished(t *testing.T) {
	var out bytes.Buffer
	usage, err := Format(strings.NewReader(fixture(t, "claude-background-completed.jsonl")), &out, "/work")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out.String(), "The subagent is done.\nFinished after 3 turns in 9s, $0.02\n") || strings.Contains(out.String(), "Stopped") {
		t.Fatalf("got:\n%s", out.String())
	}
	if usage == nil || usage.Tokens != 1000 || usage.Cost != 0.02 || *usage.Input != 800 || *usage.Output != 200 {
		t.Fatalf("usage = %+v", usage)
	}
}

// Each way a task can go: one that never ends, one Claude Code moved to the
// background, one the agent stopped and then took a turn after, one that
// failed, and foreground work, which never holds a run open.
func TestFormatFollowsEachBackgroundTask(t *testing.T) {
	stream := strings.Join([]string{
		// A foreground subagent and a foreground command, which end with
		// their calls.
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"fg","name":"Agent","input":{"description":"Look around"}}]}}`,
		`{"type":"system","subtype":"task_started","task_id":"fg1","tool_use_id":"fg","description":"Look around","task_type":"local_agent","is_backgrounded":false}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"fg","content":"Nothing here."}]}}`,
		// A command that reached its timeout, which Claude Code moved to the
		// background, and that failed.
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"slow","name":"Bash","input":{"command":"go test ./..."}}]}}`,
		`{"type":"system","subtype":"task_started","task_id":"b1","tool_use_id":"slow","description":"go test ./...","task_type":"local_bash","is_backgrounded":false}`,
		`{"type":"system","subtype":"task_updated","task_id":"b1","patch":{"is_backgrounded":true}}`,
		`{"type":"system","subtype":"task_notification","task_id":"b1","tool_use_id":"slow","status":"failed"}`,
		// A dev server the agent started and stopped itself.
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"dev","name":"Bash","input":{"command":"npm run dev","run_in_background":true}}]}}`,
		`{"type":"system","subtype":"task_started","task_id":"b2","tool_use_id":"dev","description":"npm run dev","task_type":"local_bash","is_backgrounded":true}`,
		`{"type":"system","subtype":"task_notification","task_id":"b2","tool_use_id":"dev","status":"stopped"}`,
		`{"type":"result","subtype":"success","num_turns":1,"duration_ms":1000}`,
		// A subagent Claude Code started in the background by itself, which
		// never ended.
		`{"type":"system","subtype":"task_started","task_id":"a2","tool_use_id":"late","description":"Write the docs","task_type":"local_agent","is_backgrounded":true}`,
		`{"type":"result","subtype":"success","num_turns":2,"duration_ms":2000}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	_, err := Format(strings.NewReader(stream), &out, "")
	if !errors.Is(err, errUnfinished) || strings.Contains(err.Error(), "npm run dev") || strings.Contains(err.Error(), "go test") {
		t.Fatalf("err = %v", err)
	}
	want := strings.Join([]string{
		ActionPrefix + "Start a subagent: Look around",
		ActionPrefix + "Run go test ./...",
		ActionPrefix + `Move to the background: command "go test ./..."`,
		`  failed: background command "go test ./..."`,
		ActionPrefix + "Run npm run dev",
		"Finished after 1 turns in 1s",
		ActionPrefix + `Move to the background: subagent "Write the docs"`,
		"Finished after 2 turns in 2s",
		`Stopped: background subagent "Write the docs" did not finish`,
	}, "\n") + "\n"
	if out.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}

// Run fails a Claude Code that exits 0 once it stopped background work, and
// still records the agent's end.
func TestRunFailsAnAgentWhoseBackgroundWorkWasStopped(t *testing.T) {
	dir := t.TempDir()
	streamPath, usagePath := filepath.Join(dir, "stream.jsonl"), filepath.Join(dir, UsageFile)
	if err := os.WriteFile(streamPath, []byte(fixture(t, "claude-background-stopped.jsonl")), 0o600); err != nil {
		t.Fatal(err)
	}
	clock := steppingClock()
	recordAgent(usagePath, runnerv1.Agent{Name: "implement", Harness: "claude"}, clock)
	format := func(r io.Reader, w io.Writer, cwd string) (*Usage, error) { return formatClaude(r, w, cwd, clock) }
	var stdout bytes.Buffer
	code, err := run(t.Context(), format, []string{"sh", "-c", `cat "$0"; exit 0`, streamPath}, nil, strings.NewReader(""), &stdout, io.Discard, usagePath, clock)
	if code != 1 || !errors.Is(err, errUnfinished) {
		t.Fatalf("code = %d, err = %v", code, err)
	}
	if !strings.HasSuffix(stdout.String(), "\nStopped: background subagent \"Implement the retry\" did not finish\n") {
		t.Fatalf("stdout = %q", stdout.String())
	}
	usage := readUsage(usagePath)
	if len(usage.Agents) != 1 || usage.Agents[0].EndedAt.IsZero() || usage.Cost != 0.0123 {
		t.Fatalf("usage = %+v", usage)
	}
	// An agent that exits with its own code keeps it.
	code, err = run(t.Context(), format, []string{"sh", "-c", `cat "$0"; exit 3`, streamPath}, nil, strings.NewReader(""), io.Discard, io.Discard, "", clock)
	if code != 3 || err != nil {
		t.Fatalf("code = %d, err = %v", code, err)
	}
}

// run adds a harness's env to the runner's own.
func TestRunAddsTheHarnessEnv(t *testing.T) {
	t.Setenv("JIDOKA_RUNNER_VARIABLE", "kept")
	var stdout bytes.Buffer
	command := []string{"sh", "-c", `echo "$JIDOKA_RUNNER_VARIABLE $CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS"`}
	if code, err := run(t.Context(), Format, command, claudeEnv, strings.NewReader(""), &stdout, io.Discard, "", steppingClock()); code != 0 || err != nil {
		t.Fatalf("code = %d, err = %v", code, err)
	}
	if stdout.String() != "kept 0\n" {
		t.Fatalf("stdout = %q", stdout.String())
	}
}
