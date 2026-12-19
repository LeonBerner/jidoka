package harness

import (
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// claudeCall is one Claude Code tool call and its result, as stream-json
// lines.
func claudeCall(id int, name, input, result string, failed bool) string {
	return fmt.Sprintf(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t%d","name":%q,"input":%s}]}}`+"\n", id, name, input) +
		fmt.Sprintf(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t%d","content":%q,"is_error":%t}]}}`+"\n", id, result, failed)
}

func formatClaudeStream(t *testing.T, stream string) (*Usage, string) {
	t.Helper()
	var out strings.Builder
	usage, err := formatClaude(strings.NewReader(stream), &out, "/work", nil, steppingClock())
	if err != nil {
		t.Fatal(err)
	}
	return usage, out.String()
}

func repeatLines(log string) []string {
	var lines []string
	for line := range strings.SplitSeq(log, "\n") {
		if strings.HasPrefix(line, "  same ") {
			lines = append(lines, line)
		}
	}
	return lines
}

func TestTheSameFailedCallThreeTimesIsReportedOnceAndItsCountGrows(t *testing.T) {
	var stream strings.Builder
	for i := range 4 {
		// Key order and spacing in the input do not make it another call.
		input := `{"command":"npm test","timeout":5}`
		if i%2 == 1 {
			input = `{ "timeout": 5, "command": "npm test" }`
		}
		stream.WriteString(claudeCall(i, "Bash", input, "FAIL", true))
	}
	usage, log := formatClaudeStream(t, stream.String())
	if got, want := usage.Repeats, []runnerv1.ToolRepeat{{Name: "Bash", Count: 4, Failed: true}}; !reflect.DeepEqual(got, want) {
		t.Errorf("repeats = %+v, want %+v", got, want)
	}
	if got, want := repeatLines(log), []string{"  same failure 3 times: Bash", "  same failure 4 times: Bash"}; !reflect.DeepEqual(got, want) {
		t.Errorf("lines = %q, want %q", got, want)
	}
}

func TestSuccessesAreReportedOnlyAfterMoreRepeats(t *testing.T) {
	var stream strings.Builder
	for i := range repeatedSuccesses - 1 {
		stream.WriteString(claudeCall(i, "Read", `{"file_path":"/work/a.go"}`, "package a", false))
	}
	usage, log := formatClaudeStream(t, stream.String())
	if len(usage.Repeats) != 0 || len(repeatLines(log)) != 0 {
		t.Fatalf("%d reads reported: %+v %q", repeatedSuccesses-1, usage.Repeats, repeatLines(log))
	}
	stream.WriteString(claudeCall(99, "Read", `{"file_path":"/work/a.go"}`, "package a", false))
	usage, _ = formatClaudeStream(t, stream.String())
	if want := []runnerv1.ToolRepeat{{Name: "Read", Count: repeatedSuccesses}}; !reflect.DeepEqual(usage.Repeats, want) {
		t.Errorf("repeats = %+v, want %+v", usage.Repeats, want)
	}
}

// A loop of three calls is found, though no call follows itself, and a call
// whose result changes starts again.
func TestALoopOfCallsIsFoundAndAChangedResultStartsAgain(t *testing.T) {
	var stream strings.Builder
	id := 0
	call := func(name, input, result string) {
		stream.WriteString(claudeCall(id, name, input, result, true))
		id++
	}
	for range 3 {
		call("Bash", `{"command":"make"}`, "error A")
		call("Read", `{"file_path":"/work/Makefile"}`, "no such file")
		call("Grep", `{"pattern":"all:"}`, "bad pattern")
	}
	for i := range 2 {
		call("Edit", `{"file_path":"/work/x.go"}`, "old text not found")
		call("Edit", `{"file_path":"/work/x.go"}`, fmt.Sprintf("changed %d", i))
	}
	usage, _ := formatClaudeStream(t, stream.String())
	want := []runnerv1.ToolRepeat{
		{Name: "Bash", Count: 3, Failed: true},
		{Name: "Read", Count: 3, Failed: true},
		{Name: "Grep", Count: 3, Failed: true},
	}
	if !reflect.DeepEqual(usage.Repeats, want) {
		t.Errorf("repeats = %+v\nwant      %+v", usage.Repeats, want)
	}
}

func TestTheSameCallWithAnotherInputIsAnotherCall(t *testing.T) {
	var stream strings.Builder
	for i := range 3 {
		stream.WriteString(claudeCall(i, "Bash", fmt.Sprintf(`{"command":"test %d"}`, i), "FAIL", true))
	}
	if usage, _ := formatClaudeStream(t, stream.String()); len(usage.Repeats) != 0 {
		t.Errorf("repeats = %+v", usage.Repeats)
	}
}

func TestRepeatsHoldNoInputOrResult(t *testing.T) {
	var stream strings.Builder
	for i := range 5 {
		stream.WriteString(claudeCall(i, "Bash", `{"command":"curl -H 'token: s3cr3t-input'"}`, "denied for s3cr3t-output", true))
	}
	usage, log := formatClaudeStream(t, stream.String())
	reported, _ := json.Marshal(usage.Repeats)
	for _, text := range append(repeatLines(log), string(reported)) {
		if strings.Contains(text, "s3cr3t") || strings.Contains(text, "curl") {
			t.Errorf("a repeat holds what the call sent or got: %s", text)
		}
	}
	if len(usage.Repeats) != 1 {
		t.Fatalf("repeats = %+v", usage.Repeats)
	}
}

func TestRepeatsStopAtTheCap(t *testing.T) {
	var stream strings.Builder
	id := 0
	for n := range runnerv1.MaxToolRepeats + 2 {
		for range repeatedFailures {
			stream.WriteString(claudeCall(id, "Bash", fmt.Sprintf(`{"command":"test %d"}`, n), "FAIL", true))
			id++
		}
	}
	usage, log := formatClaudeStream(t, stream.String())
	if len(usage.Repeats) != runnerv1.MaxToolRepeats {
		t.Errorf("kept %d repeats, want %d", len(usage.Repeats), runnerv1.MaxToolRepeats)
	}
	if got := len(repeatLines(log)); got != runnerv1.MaxToolRepeats+2 {
		t.Errorf("wrote %d lines, want every repeat", got)
	}
}

// Each harness's formatter feeds the counter, and one whose stream has no
// result for a call reports no repeat of it.
func TestEveryHarnessFindsRepeats(t *testing.T) {
	failure := []runnerv1.ToolRepeat{{Name: "", Count: 3, Failed: true}}
	three := func(format string) string {
		var stream strings.Builder
		for i := range 3 {
			fmt.Fprintf(&stream, format, i, i)
		}
		return stream.String()
	}
	for _, test := range []struct {
		name   string
		stream string
		tool   string
	}{
		{
			name:   "codex command",
			stream: three(`{"type":"item.started","item":{"id":"c%d","type":"command_execution","command":"go test"}}` + "\n" + `{"type":"item.completed","item":{"id":"c%d","type":"command_execution","command":"go test","aggregated_output":"FAIL","exit_code":1,"status":"failed"}}` + "\n"),
			tool:   "command_execution",
		},
		{
			name:   "codex mcp call",
			stream: three(`{"type":"item.completed","item":{"id":"c%d%d","type":"mcp_tool_call","server":"linear","tool":"get_issue","arguments":{"id":"X-1"},"error":{"message":"not found"},"status":"failed"}}` + "\n"),
			tool:   "mcp__linear__get_issue",
		},
		{
			name:   "codex web search, which has no result",
			stream: three(`{"type":"item.completed","item":{"id":"c%d%d","type":"web_search","query":"x","status":"failed"}}` + "\n"),
		},
		{
			name:   "pi",
			stream: three(`{"type":"tool_execution_start","toolCallId":"p%d","toolName":"bash","args":{"command":"go test"}}` + "\n" + `{"type":"tool_execution_end","toolCallId":"p%d","toolName":"bash","result":{"content":[{"type":"text","text":"FAIL"}]},"isError":true}` + "\n"),
			tool:   "bash",
		},
		{
			name:   "pi without results",
			stream: three(`{"type":"tool_execution_start","toolCallId":"p%d","toolName":"bash","args":{"command":"go test"}}` + "\n" + `{"type":"tool_execution_end","toolCallId":"p%d","toolName":"bash","isError":true}` + "\n"),
		},
		{
			// agy starts a command's output with the time it ran.
			name:   "agy",
			stream: three(`{"event":"step_update","step_update":{"step_index":%d,"state":"ACTIVE","step_type":"tool","tool_name":"run_command","tool_info":{"parameters":{"CommandLine":"go test"}}}}` + "\n" + `{"event":"step_update","step_update":{"step_index":%d,"state":"DONE","step_type":"tool","tool_name":"run_command","tool_info":{"output":"Created At: 2026-12-18T10:00:0` + "%[1]d" + `Z\nCommand exited with code 1.\n\nCommand output:\nFAIL"}}}` + "\n"),
			tool:   "run_command",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			formats := map[string]Formatter{
				"codex": func(r io.Reader, w io.Writer, cwd string, meter Meter) (*Usage, error) {
					return formatCodex(r, w, cwd, meter, steppingClock())
				},
				"pi": func(r io.Reader, w io.Writer, cwd string, meter Meter) (*Usage, error) {
					return formatPi(r, w, cwd, meter, steppingClock())
				},
				"agy": func(r io.Reader, w io.Writer, cwd string, meter Meter) (*Usage, error) {
					return formatAgy(r, w, cwd, meter, steppingClock())
				},
			}
			harness, _, _ := strings.Cut(test.name, " ")
			var log strings.Builder
			usage, err := formats[harness](strings.NewReader(test.stream), &log, "/work", nil)
			if err != nil || usage == nil {
				t.Fatalf("usage = %+v, err = %v", usage, err)
			}
			var want []runnerv1.ToolRepeat
			if test.tool != "" {
				want = []runnerv1.ToolRepeat{failure[0]}
				want[0].Name = test.tool
			}
			if !reflect.DeepEqual(usage.Repeats, want) {
				t.Errorf("repeats = %+v, want %+v", usage.Repeats, want)
			}
			if got := len(repeatLines(log.String())); got != len(want) {
				t.Errorf("wrote %d repeat lines, want %d:\n%s", got, len(want), log.String())
			}
		})
	}
}

func TestACPFindsRepeats(t *testing.T) {
	for _, test := range []struct {
		name, update string
		want         []runnerv1.ToolRepeat
	}{
		{
			name:   "raw output",
			update: `{"sessionUpdate":"tool_call_update","toolCallId":"a%d","status":"failed","rawOutput":"FAIL"}`,
			want:   []runnerv1.ToolRepeat{{Name: "Bash", Count: 3, Failed: true}},
		},
		{
			name:   "content",
			update: `{"sessionUpdate":"tool_call_update","toolCallId":"a%d","status":"failed","content":[{"type":"content","content":{"type":"text","text":"FAIL"}}]}`,
			want:   []runnerv1.ToolRepeat{{Name: "Bash", Count: 3, Failed: true}},
		},
		{
			name:   "no result",
			update: `{"sessionUpdate":"tool_call_update","toolCallId":"a%d","status":"failed"}`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out strings.Builder
			l := &acpLog{w: &out, calls: newToolLog(steppingClock()), open: map[string]*acpToolCall{}, tasks: map[string]*acpTask{}}
			for i := range 3 {
				for _, line := range []string{
					fmt.Sprintf(`{"sessionUpdate":"tool_call","toolCallId":"a%d","name":"Bash","kind":"execute","title":"go test","status":"pending"}`, i),
					fmt.Sprintf(`{"sessionUpdate":"tool_call_update","toolCallId":"a%d","status":"in_progress","rawInput":{"command":"go test"}}`, i),
					fmt.Sprintf(test.update, i),
				} {
					var u acpUpdate
					if err := json.Unmarshal([]byte(line), &u); err != nil {
						t.Fatal(err)
					}
					if err := l.update(u); err != nil {
						t.Fatal(err)
					}
				}
			}
			if !reflect.DeepEqual(l.calls.repeats.found, test.want) {
				t.Errorf("repeats = %+v, want %+v", l.calls.repeats.found, test.want)
			}
			if got := len(repeatLines(out.String())); got != len(test.want) {
				t.Errorf("wrote %d repeat lines, want %d:\n%s", got, len(test.want), out.String())
			}
		})
	}
}
