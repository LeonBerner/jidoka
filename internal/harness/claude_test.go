package harness

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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

// When claude --print is done waiting for background work, it stops what
// still runs and exits 0. The run fails, and says what did not finish.
func TestFormatFailsARunWhoseBackgroundWorkWasStopped(t *testing.T) {
	stream, err := os.ReadFile(filepath.Join("testdata", "claude-background-stopped.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	usage, err := Format(bytes.NewReader(stream), &out, "/work")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"Claude Code started with claude-haiku-5-5",
		"I'll hand the retry to a subagent.",
		"▸ Start a background subagent: Implement the retry",
		"▸ Run sleep 120",
		"started",
		"Finished after 2 turns in 6s, $0.00",
		`Stopped: background subagent "Implement the retry" did not finish`,
		"",
	}, "\n")
	if out.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out.String(), want)
	}
	if usage == nil || !reflect.DeepEqual(usage.Unfinished, []string{`background subagent "Implement the retry"`}) || usage.Tokens != 980 {
		t.Fatalf("usage = %+v", usage)
	}
}

// Background work that ends before the agent does is done, however it ended:
// one that failed while the agent went on, or that the agent stopped itself,
// is the agent's to handle. Each result starts the summary again, and the
// last one holds the run's usage.
func TestFormatPassesBackgroundWorkThatEnded(t *testing.T) {
	stream := `{"type":"system","subtype":"init","model":"claude-opus-5-5"}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Agent","input":{"description":"Write the tests","run_in_background":true}},{"type":"tool_use","id":"t2","name":"Agent","input":{"description":"Check the docs","run_in_background":true}}]}}
{"type":"system","subtype":"task_started","task_id":"a1","tool_use_id":"t1","description":"Write the tests","task_type":"local_agent","is_backgrounded":true}
{"type":"system","subtype":"task_started","task_id":"a2","tool_use_id":"t2","description":"Check the docs","task_type":"local_agent","is_backgrounded":true}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t3","name":"Agent","input":{"description":"Read the code"}}]}}
{"type":"system","subtype":"task_started","task_id":"a3","tool_use_id":"t3","description":"Read the code","task_type":"local_agent","is_backgrounded":false}
{"type":"system","subtype":"task_updated","task_id":"a3","patch":{"is_backgrounded":true}}
{"type":"system","subtype":"task_notification","task_id":"a3","tool_use_id":"t3","status":"completed"}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t4","name":"Bash","input":{"command":"go test ./..."}}]}}
{"type":"system","subtype":"task_started","task_id":"b1","tool_use_id":"t4","description":"go test ./...","task_type":"local_bash"}
{"type":"system","subtype":"task_started","task_id":"o1","tool_use_id":"t4","description":"An older Claude Code's task"}
{"type":"system","subtype":"task_updated","task_id":"a2","patch":{"status":"failed","error":"API error"}}
{"type":"system","subtype":"task_notification","task_id":"a2","tool_use_id":"t2","status":"failed"}
{"type":"system","subtype":"task_notification","task_id":"a1","tool_use_id":"t1","status":"stopped"}
{"type":"result","subtype":"success","num_turns":3,"duration_ms":1000,"total_cost_usd":0.1,"usage":{"input_tokens":10}}
{"type":"assistant","message":{"content":[{"type":"text","text":"Both are done."}]}}
{"type":"result","subtype":"success","num_turns":4,"duration_ms":2000,"total_cost_usd":0.25,"usage":{"input_tokens":30}}
`
	var out bytes.Buffer
	usage, err := Format(strings.NewReader(stream), &out, "/work")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"Claude Code started with claude-opus-5-5",
		"▸ Start a background subagent: Write the tests",
		"▸ Start a background subagent: Check the docs",
		"▸ Start a subagent: Read the code",
		`  moved to the background: subagent "Read the code"`,
		"▸ Run go test ./...",
		`  failed: background subagent "Check the docs"`,
		"Finished after 3 turns in 1s, $0.10",
		"Both are done.",
		"Finished after 4 turns in 2s, $0.25",
		"",
	}, "\n")
	if out.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out.String(), want)
	}
	// A foreground command that reported no end is done with its call, and
	// so is a task an older Claude Code did not say ran in the background.
	if usage == nil || usage.Unfinished != nil || usage.Tokens != 30 || usage.Cost != 0.25 {
		t.Fatalf("usage = %+v", usage)
	}
}

// A background task that never reported its end, or that Claude Code stopped
// with only a task_updated patch, did not finish. So did one it marked as in
// the background only by its type.
func TestFormatFailsBackgroundWorkThatNeverEnded(t *testing.T) {
	stream := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"npm run build","run_in_background":true}}]}}
{"type":"system","subtype":"task_started","task_id":"b1","tool_use_id":"t1","description":"Build the app","task_type":"local_bash"}
{"type":"system","subtype":"task_started","task_id":"w1","description":"Review","task_type":"local_workflow"}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t2","name":"Task","input":{"description":"Fix the lint"}}]}}
{"type":"system","subtype":"task_started","task_id":"a1","tool_use_id":"t2","description":"Fix the lint","task_type":"local_agent","is_backgrounded":true}
{"type":"result","subtype":"success","num_turns":1,"duration_ms":1000,"usage":{"input_tokens":10}}
{"type":"system","subtype":"task_updated","task_id":"a1","patch":{"status":"killed"}}
`
	var out bytes.Buffer
	usage, err := Format(strings.NewReader(stream), &out, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{`background command "Build the app"`, `background workflow "Review"`, `background subagent "Fix the lint"`}
	if usage == nil || !reflect.DeepEqual(usage.Unfinished, want) {
		t.Fatalf("usage = %+v", usage)
	}
	if !strings.Contains(out.String(), "▸ Start a subagent: Fix the lint\n  moved to the background: subagent \"Fix the lint\"\n") ||
		!strings.HasSuffix(out.String(), "Stopped: background subagent \"Fix the lint\" did not finish\n") {
		t.Fatalf("got:\n%s", out.String())
	}
}

// A claude that exits 0 after Claude Code stopped its background work fails
// the step, and the step's usage still records the agent's end. Claude Code
// runs with no ceiling of its own on the wait.
func TestRunFailsAClaudeWhoseBackgroundWorkWasStopped(t *testing.T) {
	fixture, err := filepath.Abs(filepath.Join("testdata", "claude-background-stopped.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := "#!/bin/sh\necho \"ceiling=$CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS\" >&2\ncat '" + fixture + "'\nexit 0\n"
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
	code, err := Agent{Name: "implement", Harness: "claude"}.run(t.Context(), "Rules.", "Fix it.", 0, &stdout, &stderr, usagePath, noAdapter, steppingClock())
	if err != nil || code != 1 {
		t.Fatalf("code = %d, err = %v", code, err)
	}
	if stderr.String() != "ceiling=0\n" || !strings.HasSuffix(stdout.String(), "Stopped: background subagent \"Implement the retry\" did not finish\n") {
		t.Fatalf("stdout = %q, stderr = %q", stdout.String(), stderr.String())
	}
	usage := readUsage(usagePath)
	if len(usage.Agents) != 1 || usage.Agents[0].EndedAt.IsZero() || usage.Agents[0].Model != "claude-haiku-5-5" || usage.Tokens != 980 {
		t.Fatalf("usage = %+v", usage)
	}
}
