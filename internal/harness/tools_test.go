package harness

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

var clockStart = time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)

func steppingClock() func() time.Time {
	at := clockStart.Add(-time.Second)
	return func() time.Time {
		at = at.Add(time.Second)
		return at
	}
}

func at(seconds int) time.Time { return clockStart.Add(time.Duration(seconds) * time.Second) }

func checkReport(t *testing.T, usage *Usage, input, output int64, tools []runnerv1.ToolCall) {
	t.Helper()
	if usage == nil {
		t.Fatal("usage = nil")
	}
	if usage.Input == nil || *usage.Input != input || usage.Output == nil || *usage.Output != output {
		t.Errorf("input, output = %v, %v, want %d, %d", usage.Input, usage.Output, input, output)
	}
	if !reflect.DeepEqual(usage.Tools, tools) {
		t.Errorf("tools = %+v\nwant   %+v", usage.Tools, tools)
	}
}

const claudeToolStream = `{"type":"system","subtype":"init","model":"claude-sonnet"}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"/work/secret.txt"}},{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"npm test"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t2","content":"FAIL password=hunter2","is_error":true},{"type":"tool_result","tool_use_id":"t1","content":"ok","is_error":false}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t3","name":"mcp__linear__get_issue","input":{}}]}}
{"type":"result","subtype":"success","num_turns":2,"duration_ms":1000,"total_cost_usd":0.1,"usage":{"input_tokens":100,"output_tokens":50,"cache_creation_input_tokens":20,"cache_read_input_tokens":1000}}
`

func TestClaudeReportsItsTokenSplitAndToolCalls(t *testing.T) {
	usage, err := formatClaude(strings.NewReader(claudeToolStream), io.Discard, "/work", nil, steppingClock())
	if err != nil {
		t.Fatal(err)
	}
	checkReport(t, usage, 1120, 50, []runnerv1.ToolCall{
		{Name: "Read", StartedAt: at(0), EndedAt: at(3)},
		{Name: "Bash", StartedAt: at(1), EndedAt: at(2), Failed: true},
		{Name: "mcp__linear__get_issue", StartedAt: at(4)},
	})
	if usage.Tokens != 1170 {
		t.Errorf("tokens = %d", usage.Tokens)
	}
	recorded, _ := json.Marshal(usage.Tools)
	for _, leak := range []string{"hunter2", "secret.txt", "npm test", "FAIL"} {
		if strings.Contains(string(recorded), leak) {
			t.Errorf("tool calls hold %q: %s", leak, recorded)
		}
	}
}

func TestClaudeCapsToolCallsAndCountsTheRest(t *testing.T) {
	var stream strings.Builder
	total := runnerv1.MaxToolCalls + 3
	for i := range total {
		fmt.Fprintf(&stream, `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t%d","name":"Bash","input":{}}]}}`+"\n", i)
		fmt.Fprintf(&stream, `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t%d","is_error":true}]}}`+"\n", i)
	}
	usage, err := formatClaude(strings.NewReader(stream.String()), io.Discard, "", nil, steppingClock())
	if err != nil || usage == nil {
		t.Fatalf("usage = %+v, err = %v", usage, err)
	}
	if len(usage.Tools) != runnerv1.MaxToolCalls || usage.ToolsDropped != 3 {
		t.Fatalf("kept %d, dropped %d", len(usage.Tools), usage.ToolsDropped)
	}
	if usage.Input != nil {
		t.Errorf("a stream without a result reported tokens: %v", *usage.Input)
	}
}

func TestCodexReportsItsTokenSplitAndToolCalls(t *testing.T) {
	usage, err := formatCodex(strings.NewReader(codexStream), io.Discard, "/work", nil, steppingClock())
	if err != nil {
		t.Fatal(err)
	}
	checkReport(t, usage, 120, 30, []runnerv1.ToolCall{
		{Name: "command_execution", StartedAt: at(0), EndedAt: at(1), Failed: true},
		{Name: "file_change", StartedAt: at(2), EndedAt: at(2)},
		{Name: "mcp__linear__get_issue", StartedAt: at(3), EndedAt: at(3)},
	})
}

func TestPiReportsItsTokenSplitAndToolCalls(t *testing.T) {
	usage, err := formatPi(strings.NewReader(piStream), io.Discard, "/work", nil, steppingClock())
	if err != nil {
		t.Fatal(err)
	}
	checkReport(t, usage, 110, 20, []runnerv1.ToolCall{
		{Name: "read", StartedAt: at(0), EndedAt: at(1)},
		{Name: "bash", StartedAt: at(2), EndedAt: at(3), Failed: true},
	})
}

func TestAgyReportsItsTokenSplitAndToolCalls(t *testing.T) {
	usage, err := formatAgy(strings.NewReader(agyStream), io.Discard, "/work", nil, steppingClock())
	if err != nil {
		t.Fatal(err)
	}
	checkReport(t, usage, 10850+6579, 83, []runnerv1.ToolCall{
		{Name: "run_command", StartedAt: at(0), EndedAt: at(1), Failed: true},
		{Name: "replace_file_content", StartedAt: at(2), EndedAt: at(3)},
	})
}

func TestToolCallsSurviveARunThatReportsNoUsage(t *testing.T) {
	stream := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{}}]}}` + "\n"
	usage, err := formatClaude(strings.NewReader(stream), io.Discard, "", nil, steppingClock())
	if err != nil || usage == nil || len(usage.Tools) != 1 || usage.Input != nil {
		t.Fatalf("usage = %+v, err = %v", usage, err)
	}
	if usage, _ := formatClaude(strings.NewReader("hello\n"), io.Discard, "", nil, steppingClock()); usage != nil {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestUsageFileHoldsEachAgentOfAStep(t *testing.T) {
	path := filepath.Join(t.TempDir(), contract.UsageFile)
	clock := steppingClock()
	format := func(r io.Reader, w io.Writer, cwd string, meter Meter) (*Usage, error) {
		return formatClaude(r, w, cwd, meter, clock)
	}
	script := func(lines ...string) []string {
		return []string{"sh", "-c", "printf '%s\\n' '" + strings.Join(lines, "' '") + "'"}
	}
	agent := func(name string, command []string) {
		recordAgent(path, runnerv1.Agent{Name: name, ReportedOptions: runnerv1.ReportedOptions{Harness: "claude"}}, clock)
		if code, err := run(t.Context(), format, command, nil, strings.NewReader(""), io.Discard, io.Discard, path, nil, nil, clock); err != nil || code != 0 {
			t.Fatalf("code = %d, err = %v", code, err)
		}
	}
	agent("implement", script(
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"a","name":"Bash","input":{}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"a","is_error":false}]}}`,
		`{"type":"result","subtype":"success","total_cost_usd":0.1,"usage":{"input_tokens":10,"output_tokens":4,"cache_read_input_tokens":90}}`,
	))
	agent("review", script(`just text`))

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var usage Usage
	if err := json.Unmarshal(data, &usage); err != nil {
		t.Fatal(err)
	}
	want := []runnerv1.Agent{
		{
			Name: "implement", ReportedOptions: runnerv1.ReportedOptions{Harness: "claude"},
			StartedAt: at(0), EndedAt: at(3),
			InputTokens: tokens(100), OutputTokens: tokens(4), CachedInputTokens: tokens(90),
			Tools: []runnerv1.ToolCall{{Name: "Bash", StartedAt: at(1), EndedAt: at(2)}},
		},
		{Name: "review", ReportedOptions: runnerv1.ReportedOptions{Harness: "claude"}, StartedAt: at(4), EndedAt: at(5)},
	}
	if !reflect.DeepEqual(usage.Agents, want) || usage.Tokens != 104 {
		t.Fatalf("agents = %+v\nwant     %+v\ntokens = %d", usage.Agents, want, usage.Tokens)
	}
}
