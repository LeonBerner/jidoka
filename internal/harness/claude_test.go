package harness

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const stream = `{"type":"system","subtype":"init","model":"claude-sonnet","cwd":"/work"}
{"type":"assistant","message":{"content":[{"type":"text","text":"I'll look at the upload retry first.\n"},{"type":"tool_use","name":"Read","input":{"file_path":"/work/src/upload.ts"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","content":"export function upload() {}","is_error":false}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"npm test -- upload\nnpm run lint"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","content":[{"type":"text","text":"FAIL src/upload.test.ts\nmore"}],"is_error":true}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Edit","input":{"file_path":"/work/src/upload.ts"}},{"type":"tool_use","name":"Grep","input":{"pattern":"retry"}},{"type":"tool_use","name":"mcp__linear__get_issue","input":{}}]}}
plain output from a hook
{"type":"result","subtype":"success","is_error":false,"num_turns":7,"duration_ms":192400,"total_cost_usd":0.4213,"usage":{"input_tokens":100,"output_tokens":50,"cache_creation_input_tokens":20,"cache_read_input_tokens":1000}}
`

func TestFormatTurnsStreamJSONIntoLines(t *testing.T) {
	var out bytes.Buffer
	usage, err := Format(strings.NewReader(stream), &out, "/work")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"Claude Code started with claude-sonnet",
		"I'll look at the upload retry first.",
		"▸ Read src/upload.ts",
		"▸ Run npm test -- upload",
		"  failed: FAIL src/upload.test.ts",
		"▸ Edit src/upload.ts",
		"▸ Search for retry",
		"▸ Use mcp__linear__get_issue",
		"plain output from a hook",
		"Finished after 7 turns in 3m12s, $0.42",
		"",
	}, "\n")
	if out.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out.String(), want)
	}
	if usage == nil || usage.Tokens != 1170 || usage.Cost != 0.4213 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestFormatReadsAResultWhoseTypeIsNotTheFirstKey(t *testing.T) {
	var out bytes.Buffer
	line := `{"duration_api_ms":185000,"type":"result","subtype":"success","is_error":false,"num_turns":3,"duration_ms":4000,"total_cost_usd":0.25,"usage":{"input_tokens":10,"output_tokens":5,"cache_creation_input_tokens":2,"cache_read_input_tokens":100}}`
	usage, err := Format(strings.NewReader(line+"\n"), &out, "")
	if err != nil {
		t.Fatal(err)
	}
	if usage == nil || usage.Tokens != 117 || usage.Cost != 0.25 {
		t.Fatalf("usage = %+v", usage)
	}
	if out.String() != "Finished after 3 turns in 4s, $0.25\n" {
		t.Fatalf("got %q", out.String())
	}
}

func TestFormatPassesOtherOutputThrough(t *testing.T) {
	var out bytes.Buffer
	usage, err := Format(strings.NewReader("hello\n{\"not\":\"an event\"}\n{\"type\":broken\n{\"type\":\"progress\",\"text\":\"working\"}\n{\"text\":\"x\",\"type\":\"progress\"}\nnull\n[1]\n"), &out, "")
	if err != nil || usage != nil {
		t.Fatalf("usage = %v, err = %v", usage, err)
	}
	if out.String() != "hello\n{\"not\":\"an event\"}\n{\"type\":broken\n{\"type\":\"progress\",\"text\":\"working\"}\n{\"text\":\"x\",\"type\":\"progress\"}\nnull\n[1]\n" {
		t.Fatalf("got %q", out.String())
	}
}

func TestFormatSaysWhenClaudeStopsWithAnError(t *testing.T) {
	var out bytes.Buffer
	if _, err := Format(strings.NewReader(`{"type":"result","subtype":"error_max_turns","is_error":true,"num_turns":30,"duration_ms":60000}`+"\n"), &out, ""); err != nil {
		t.Fatal(err)
	}
	if out.String() != "Stopped (error_max_turns) after 30 turns in 1m0s\n" {
		t.Fatalf("got %q", out.String())
	}
}

func TestRunKeepsTheExitCodeAndWritesUsage(t *testing.T) {
	usagePath := filepath.Join(t.TempDir(), UsageFile)
	script := `printf '%s\n' '{"type":"result","subtype":"success","num_turns":1,"duration_ms":1000,"total_cost_usd":0.01,"usage":{"input_tokens":3,"output_tokens":4}}'; echo oops >&2; exit 3`
	var out, errs bytes.Buffer
	code, err := Run(t.Context(), Format, []string{"sh", "-c", script}, strings.NewReader(""), &out, &errs, usagePath)
	if err != nil || code != 3 {
		t.Fatalf("code = %d, err = %v", code, err)
	}
	if out.String() != "Finished after 1 turns in 1s, $0.01\n" || errs.String() != "oops\n" {
		t.Fatalf("stdout = %q, stderr = %q", out.String(), errs.String())
	}
	data, err := os.ReadFile(usagePath)
	if err != nil {
		t.Fatal(err)
	}
	var usage Usage
	if err := json.Unmarshal(data, &usage); err != nil || usage.Tokens != 7 || usage.Cost != 0.01 {
		t.Fatalf("usage = %+v, err = %v", usage, err)
	}
}

func TestRunAddsUpEveryAgentInAStep(t *testing.T) {
	usagePath := filepath.Join(t.TempDir(), UsageFile)
	for _, tokens := range []string{"10", "20"} {
		script := `printf '%s\n' '{"type":"result","subtype":"success","total_cost_usd":0.1,"usage":{"input_tokens":` + tokens + `}}'`
		if code, err := Run(t.Context(), Format, []string{"sh", "-c", script}, strings.NewReader(""), io.Discard, io.Discard, usagePath); err != nil || code != 0 {
			t.Fatalf("code = %d, err = %v", code, err)
		}
	}
	data, _ := os.ReadFile(usagePath)
	var usage Usage
	if err := json.Unmarshal(data, &usage); err != nil || usage.Tokens != 30 || math.Abs(usage.Cost-0.2) > 1e-9 {
		t.Fatalf("usage = %+v, err = %v", usage, err)
	}
}

func TestRunNeedsACommand(t *testing.T) {
	if code, err := Run(t.Context(), Format, nil, nil, nil, nil, ""); err == nil || code != 2 {
		t.Fatalf("code = %d, err = %v", code, err)
	}
}

// Claude Code names its model when it starts, so a step that stops before
// the result still says which model ran.
func TestFormatKeepsTheModelClaudeStartedWith(t *testing.T) {
	stream := `{"type":"system","subtype":"init","model":"claude-opus-5-5"}` + "\n"
	usage, err := Format(strings.NewReader(stream), io.Discard, "/work")
	if err != nil || usage == nil || usage.Model != "claude-opus-5-5" || usage.Tokens != 0 {
		t.Fatalf("usage = %+v, err = %v", usage, err)
	}
	stream += `{"type":"result","subtype":"success","total_cost_usd":0.1,"usage":{"input_tokens":3}}` + "\n"
	usage, err = Format(strings.NewReader(stream), io.Discard, "/work")
	if err != nil || usage == nil || usage.Model != "claude-opus-5-5" || usage.Tokens != 3 || usage.Cost != 0.1 || usage.CostUnknown {
		t.Fatalf("usage = %+v, err = %v", usage, err)
	}
}

// Claude Code reports its rate limit as it goes. Within the limit it says
// nothing; near or over it, a short notice, never the raw JSON.
func TestFormatTurnsRateLimitEventsIntoNotices(t *testing.T) {
	var out bytes.Buffer
	stream := `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","resetsAt":1795400000,"rateLimitType":"five_hour"},"uuid":"u1","session_id":"s1"}
{"type":"rate_limit_event","rate_limit_info":{"status":"allowed_warning","resetsAt":1795400000,"rateLimitType":"seven_day","utilization":0.91},"uuid":"u2","session_id":"s1"}
{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1795400000,"rateLimitType":"five_hour"},"uuid":"u3","session_id":"s1"}
{"type":"rate_limit_event","rate_limit_info":{"status":"rejected"}}
{"type":"rate_limit_event"}
`
	if _, err := Format(strings.NewReader(stream), &out, ""); err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"Near the seven-day rate limit (91% used)",
		"Hit the five-hour rate limit, resets at 2026-11-23 02:13 UTC",
		"Hit the rate limit",
		"",
	}, "\n")
	if out.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}

// Agents link files they mention with file:// URLs to the runner's workspace,
// which no one reading the log can open, so the log shows the path in the
// repository instead.
func TestFormatTurnsWorkspaceFileLinksIntoRepositoryPaths(t *testing.T) {
	var out bytes.Buffer
	line := `{"type":"assistant","message":{"content":[{"type":"text","text":"Fixed [upload.ts](file:///work/src/upload.ts#L12) and file:///work/README.md. See file:///work, [repo](file:///work/), file:///work/, https://example.com/file:///work/x, file:///workspace/other.go and file:///etc/hosts."}]}}`
	if _, err := Format(strings.NewReader(line+"\n"), &out, "/work"); err != nil {
		t.Fatal(err)
	}
	want := "Fixed [upload.ts](src/upload.ts#L12) and README.md. See ., [repo](.), ., https://example.com/file:///work/x, file:///workspace/other.go and file:///etc/hosts.\n"
	if out.String() != want {
		t.Fatalf("got  %q\nwant %q", out.String(), want)
	}
}

func TestAgyFormatTurnsWorkspaceFileLinksIntoRepositoryPaths(t *testing.T) {
	var out bytes.Buffer
	stream := `{"event":"step_update","step_update":{"state":"ACTIVE","step_type":"agent_response","text_delta":"Changed [retry.go](file:///work/internal/"}}
{"event":"step_update","step_update":{"state":"DONE","step_type":"agent_response","text_delta":"retry.go)."}}
`
	if _, err := (Agy{}).Format(strings.NewReader(stream), &out, "/work/"); err != nil {
		t.Fatal(err)
	}
	if want := "Changed [retry.go](internal/retry.go).\n"; out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}
}

// A run cut off mid-answer still has its links turned into paths.
func TestAgyFormatTurnsFileLinksIntoPathsInACutOffAnswer(t *testing.T) {
	var out bytes.Buffer
	stream := `{"event":"step_update","step_update":{"state":"ACTIVE","step_type":"agent_response","text_delta":"Changing [retry.go](file:///work/internal/retry.go)"}}
`
	if _, err := (Agy{}).Format(strings.NewReader(stream), &out, "/work"); err != nil {
		t.Fatal(err)
	}
	if want := "Changing [retry.go](internal/retry.go)\n"; out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}
}

// formatFixture formats a stream Claude Code wrote, from testdata.
func formatFixture(t *testing.T, name string) (string, *Usage) {
	t.Helper()
	stream, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var out bytes.Buffer
	usage, err := Format(stream, &out, "/work")
	if err != nil {
		t.Fatal(err)
	}
	return out.String(), usage
}

// Claude Code stops background work still running after the last turn, and
// exits 0. The step must not pass for work that never finished.
func TestFormatSaysWhenClaudeCodeStopsBackgroundWork(t *testing.T) {
	out, usage := formatFixture(t, "claude-background-stopped.jsonl")
	want := strings.Join([]string{
		"Claude Code started with claude-sonnet-5-5",
		"Starting the subagent.",
		ActionPrefix + "Start a background subagent: Sleep a while",
		"started",
		ActionPrefix + `Run python3 -c "import time; time.sleep(60)"`,
		"Finished after 2 turns in 0s, $0.00",
		`Stopped: background subagent "Sleep a while" did not finish`,
		"",
	}, "\n")
	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
	if usage == nil || !slices.Equal(usage.Unfinished, []string{`background subagent "Sleep a while"`}) {
		t.Fatalf("usage = %+v", usage)
	}
}

// Background work that ends before Claude Code exits leaves the step to the
// exit code. Each result counts the tokens of its own turns, and the last
// one's cost is the run's.
func TestFormatPassesBackgroundWorkThatFinished(t *testing.T) {
	out, usage := formatFixture(t, "claude-background-completed.jsonl")
	if !strings.HasSuffix(out, "\ndone\nClaude Code started with claude-sonnet-5-5\nstarted\nFinished after 2 turns in 0s, $0.00\nFinished after 1 turns in 0s, $0.00\n") {
		t.Fatalf("got:\n%s", out)
	}
	if usage == nil || len(usage.Unfinished) != 0 || usage.Tokens != 45 || usage.Cost != 0.00042000000000000007 || *usage.Input != 30 || *usage.Output != 15 {
		t.Fatalf("usage = %+v", usage)
	}
	// A task the agent stopped itself is its own choice.
	if _, usage := formatFixture(t, "claude-task-stop.jsonl"); usage == nil || len(usage.Unfinished) != 0 {
		t.Fatalf("a task the agent stopped: usage = %+v", usage)
	}
}

// A background task that failed is the agent's to handle, so it shows and
// the step goes on. One that never ended did not finish. A task a subagent
// started is the subagent's, and a task moved to the background later counts
// as background work.
func TestFormatFollowsEachBackgroundTask(t *testing.T) {
	stream := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Agent","input":{"description":"Fix the flaky test","run_in_background":true}},{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"go test ./...","run_in_background":true}},{"type":"tool_use","id":"t3","name":"Agent","input":{"description":"Review the diff"}}]}}
{"type":"system","subtype":"task_started","task_id":"a1","tool_use_id":"t1","description":"Fix the flaky test","task_type":"local_agent","is_backgrounded":true}
{"type":"system","subtype":"task_started","task_id":"b1","tool_use_id":"t2","description":"Run the tests","task_type":"local_bash","is_backgrounded":true}
{"type":"system","subtype":"task_started","task_id":"a2","tool_use_id":"t3","description":"Review the diff","task_type":"local_agent","is_backgrounded":false}
{"type":"system","subtype":"task_started","task_id":"b2","description":"Build","task_type":"local_bash","is_backgrounded":false,"parent_task_id":"a2"}
{"type":"system","subtype":"task_updated","task_id":"a2","patch":{"is_backgrounded":true}}
{"type":"system","subtype":"task_notification","task_id":"a1","tool_use_id":"t1","status":"failed","summary":"Fix the flaky test"}
{"type":"system","subtype":"task_updated","task_id":"b1","patch":{"status":"completed"}}
{"type":"result","subtype":"success","num_turns":3,"duration_ms":5000,"usage":{"input_tokens":3}}
`
	var out bytes.Buffer
	usage, err := Format(strings.NewReader(stream), &out, "")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		ActionPrefix + "Start a background subagent: Fix the flaky test",
		ActionPrefix + "Run go test ./...",
		ActionPrefix + "Start a subagent: Review the diff",
		`  failed: background subagent "Fix the flaky test"`,
		"Finished after 3 turns in 5s",
		`Stopped: background subagent "Review the diff" did not finish`,
		"",
	}, "\n")
	if out.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out.String(), want)
	}
	if usage == nil || !slices.Equal(usage.Unfinished, []string{`background subagent "Review the diff"`}) {
		t.Fatalf("usage = %+v", usage)
	}
}

// Jidoka runs Claude Code with no background-wait ceiling, and a run whose
// background work Claude Code stopped fails, though Claude Code exited 0.
// The agent still ends in the usage file.
func TestAgentFailsAClaudeRunWhoseBackgroundWorkStopped(t *testing.T) {
	bin := t.TempDir()
	fixture, err := filepath.Abs(filepath.Join("testdata", "claude-background-stopped.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncat '" + fixture + "'\necho \"ceiling=$CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS\" >&2\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS", "600000")
	usagePath := filepath.Join(t.TempDir(), UsageFile)
	noAdapter := func(name string) (string, error) {
		if name == "claude-agent-acp" {
			return "", exec.ErrNotFound
		}
		return exec.LookPath(name)
	}
	var stdout, stderr bytes.Buffer
	code, err := Agent{Name: "implement", Harness: "claude"}.Run(t.Context(), "Rules.", "Fix it.", 0, &stdout, &stderr, usagePath, noAdapter)
	if err != nil || code != 1 {
		t.Fatalf("code = %d, err = %v", code, err)
	}
	if !strings.HasSuffix(stdout.String(), "\nStopped: background subagent \"Sleep a while\" did not finish\n") || stderr.String() != "ceiling=0\n" {
		t.Fatalf("stdout = %q, stderr = %q", stdout.String(), stderr.String())
	}
	usage := readUsage(usagePath)
	if len(usage.Agents) != 1 || usage.Agents[0].EndedAt.IsZero() || usage.Tokens != 30 {
		t.Fatalf("usage = %+v", usage)
	}
}
