package harness

import (
	"bytes"
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func TestEachNamedHarnessHasASpec(t *testing.T) {
	if got, want := slices.Sorted(maps.Keys(specs)), contract.HarnessNames(); !slices.Equal(got, want) {
		t.Fatalf("specs has %q, want %q", got, want)
	}
}

func TestAnAgentFilesProgramReplacesTheHarnesss(t *testing.T) {
	agent := Agent{Agent: contract.Agent{AgentOptions: contract.AgentOptions{Harness: "codex"}, Program: "/opt/bin/codex"}}
	args, stdin, _ := agent.command(Request{System: "Rules.", Prompt: "Fix it.", AgentOptions: contract.AgentOptions{Model: "gpt-5"}})
	if args[0] != "/opt/bin/codex" || !slices.Contains(args, "gpt-5") || stdin != "Rules.\n\n# The task\n\nFix it." {
		t.Fatalf("args = %q, stdin = %q", args, stdin)
	}
}

func TestEachHarnessBuildsItsCommand(t *testing.T) {
	request := Request{System: "Rules.", Prompt: "Fix it.", AgentOptions: contract.AgentOptions{Model: "m"}}
	for _, test := range []struct {
		harness string
		args    []string
		stdin   string
		env     []string
	}{
		{"claude", []string{"claude", "--print", "--verbose", "--output-format", "stream-json", "--dangerously-skip-permissions", "--setting-sources", "user", "--disallowedTools", "ScheduleWakeup,CronCreate", "--append-system-prompt", "Rules.", "--model", "m"}, "Fix it.", []string{"CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=0"}},
		{"codex", []string{"codex", "exec", "--json", "--skip-git-repo-check", "--dangerously-bypass-approvals-and-sandbox", "--model", "m", "-"}, "Rules.\n\n# The task\n\nFix it.", nil},
		{"pi", []string{"pi", "--print", "--mode", "json", "--no-session", "--append-system-prompt", "Rules.", "--model", "m", "--", "Fix it."}, "", nil},
		{"agy", []string{"agy", "--print", "Rules.\n\n# The task\n\nFix it.", "--output-format", "stream-json", "--dangerously-skip-permissions", "--model", "m"}, "", nil},
	} {
		args, stdin, env := Agent{Agent: contract.Agent{AgentOptions: contract.AgentOptions{Harness: test.harness}}}.command(request)
		if !slices.Equal(args, test.args) || stdin != test.stdin || !slices.Equal(env, test.env) {
			t.Errorf("%s: args = %q, stdin = %q, env = %q", test.harness, args, stdin, env)
		}
	}
	if got := strings.Join(contract.HarnessNames(), ","); got != "agy,claude,codex,pi" {
		t.Errorf("a runner looks for %s", got)
	}
	for name, want := range map[string]string{
		"claude": "--model m --effort high --advisor opus",
		"codex":  "--model m -c model_reasoning_effort=high -",
		"pi":     "--model m --thinking high -- Fix it.",
	} {
		with := request
		with.Effort = "high"
		if name == "claude" {
			with.Advisor = "opus"
		}
		if args, _, _ := (Agent{Agent: contract.Agent{AgentOptions: contract.AgentOptions{Harness: name}}}).command(with); !strings.HasSuffix(strings.Join(args, " "), want) {
			t.Errorf("%s with an effort: args = %q, want them to end %q", name, args, want)
		}
	}
	args, _ := (Claude{}).Command(Request{System: "Rules."})
	for _, flag := range []string{"--model", "--effort", "--advisor"} {
		if slices.Contains(args, flag) {
			t.Fatalf("an empty value still passed %s: %q", flag, args)
		}
	}
	if args, stdin := (Pi{}).Command(Request{System: "Rules.", Prompt: "--help\n- list item"}); stdin != "" || len(args) < 2 || args[len(args)-2] != "--" || args[len(args)-1] != "--help\n- list item" {
		t.Fatalf("pi flag-like prompt: args = %q, stdin = %q", args, stdin)
	}
}

const codexStream = `{"type":"thread.started","thread_id":"t1"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"i0","type":"agent_message","text":"Looking at the retry.\n"}}
{"type":"item.started","item":{"id":"i1","type":"command_execution","command":"go test ./...","status":"in_progress"}}
{"type":"item.completed","item":{"id":"i1","type":"command_execution","command":"go test ./...","exit_code":1,"status":"failed"}}
{"type":"item.completed","item":{"id":"i2","type":"file_change","changes":[{"path":"/work/upload.go","kind":"update"}],"status":"completed"}}
{"type":"item.completed","item":{"id":"i3","type":"mcp_tool_call","server":"linear","tool":"get_issue","status":"completed"}}
not json at all
{"type":"turn.completed","usage":{"input_tokens":120,"cached_input_tokens":100,"output_tokens":30}}
`

func TestCodexFormatTurnsEventsIntoLines(t *testing.T) {
	var out bytes.Buffer
	usage, err := Codex{}.Format(strings.NewReader(codexStream), &out, "/work", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"Codex started",
		"Looking at the retry.",
		contract.ActionPrefix + "Run go test ./...",
		"  failed with status 1",
		contract.ActionPrefix + "Edit upload.go",
		contract.ActionPrefix + "Use linear get_issue",
		"not json at all",
		"Finished turn 1",
	}, "\n") + "\n"
	if out.String() != want {
		t.Fatalf("output =\n%s\nwant\n%s", out.String(), want)
	}
	if usage == nil || usage.Tokens != 150 || usage.Cost != 0 || *usage.CachedInput != 100 {
		t.Fatalf("usage = %+v", usage)
	}
}

const piStream = `{"type":"agent_start"}
{"type":"turn_start"}
{"type":"tool_execution_start","toolCallId":"c1","toolName":"read","args":{"path":"/work/upload.go"}}
{"type":"tool_execution_end","toolCallId":"c1","toolName":"read","isError":false}
{"type":"tool_execution_start","toolCallId":"c2","toolName":"bash","args":{"command":"go test ./...\necho done"}}
{"type":"tool_execution_end","toolCallId":"c2","toolName":"bash","isError":true}
{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"ignored"}]}}
{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"Fixed the retry."}],"usage":{"input":100,"output":20,"cacheRead":5,"cacheWrite":5,"cost":{"total":0.25}},"stopReason":"stop"}}
{"type":"turn_end"}
{"type":"agent_end"}
`

func TestPiFormatTurnsEventsIntoLines(t *testing.T) {
	var out bytes.Buffer
	usage, err := Pi{}.Format(strings.NewReader(piStream), &out, "/work", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"Pi started",
		contract.ActionPrefix + "Read upload.go",
		contract.ActionPrefix + "Run go test ./...",
		"  failed: bash",
		"Fixed the retry.",
		"Finished after 1 turns",
	}, "\n") + "\n"
	if out.String() != want {
		t.Fatalf("output =\n%s\nwant\n%s", out.String(), want)
	}
	if usage == nil || usage.Tokens != 130 || usage.Cost != 0.25 || *usage.CachedInput != 5 {
		t.Fatalf("usage = %+v", usage)
	}
}

// agyStream is a real agy 1.5.14 run with gemini-4-neon-high, with the init
// tool list cut short, a failing command and an edit added.
const agyStream = `{"event":"init","conversation_id":"c1","init":{"model":"gemini-4-neon-high","cwd":"/work","tools":["run_command","view_file"],"permission_mode":"always-proceed"}}
{"event":"step_update","step_update":{"conversation_id":"c1","step_index":0,"state":"DONE","step_type":"user_input"}}
{"event":"step_update","step_update":{"conversation_id":"c1","step_index":1,"state":"DONE","step_type":"agent_response","text_delta":"Looking at the retry.","usage":{"input_tokens":8636,"output_tokens":73,"total_tokens":8709}}}
{"event":"step_update","step_update":{"conversation_id":"c1","step_index":2,"state":"ACTIVE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"go test ./...\necho done"}}}}
{"event":"step_update","step_update":{"conversation_id":"c1","step_index":2,"state":"DONE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"go test ./..."},"output":"Created At: 2026-11-21T22:47:16Z\nCommand exited with code 1.\n\nCommand output:\nFAIL\r\n"}}}
{"event":"step_update","step_update":{"conversation_id":"c1","step_index":3,"state":"ACTIVE","step_type":"tool","tool_name":"replace_file_content","tool_info":{"name":"replace_file_content","parameters":{"TargetFile":"/work/upload.go"}}}}
{"event":"step_update","step_update":{"conversation_id":"c1","step_index":3,"state":"DONE","step_type":"tool","tool_name":"replace_file_content","tool_info":{"name":"replace_file_content","output":"ok"}}}
not json at all
{"event":"step_update","step_update":{"conversation_id":"c1","step_index":4,"state":"ACTIVE","step_type":"agent_response","text_delta":"done"}}
{"event":"step_update","step_update":{"conversation_id":"c1","step_index":4,"state":"DONE","step_type":"agent_response","text_delta":"\n","usage":{"input_tokens":2214,"output_tokens":10,"cache_read_tokens":6579,"total_tokens":2224}}}
{"event":"result","result":{"conversation_id":"c1","status":"SUCCESS","response":"done\n","num_turns":1,"usage":{"input_tokens":10850,"output_tokens":83,"thinking_tokens":42,"cache_read_tokens":6579,"total_tokens":10933}}}
`

func TestAgyFormatTurnsEventsIntoLines(t *testing.T) {
	var out bytes.Buffer
	usage, err := Agy{}.Format(strings.NewReader(agyStream), &out, "/work", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"Antigravity started with gemini-4-neon-high",
		"Looking at the retry.",
		contract.ActionPrefix + "Run go test ./...",
		"  failed with status 1",
		contract.ActionPrefix + "Edit upload.go",
		"not json at all",
		"done",
		"Finished after 1 turns",
	}, "\n") + "\n"
	if out.String() != want {
		t.Fatalf("output =\n%s\nwant\n%s", out.String(), want)
	}
	if usage == nil || usage.Tokens != 10933+6579 || usage.Cost != 0 || !usage.CostUnknown || usage.Model != "gemini-4-neon-high" || *usage.CachedInput != 6579 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestAgyFormatReportsAFailedRun(t *testing.T) {
	var out bytes.Buffer
	stream := `{"event":"step_update","step_update":{"state":"ACTIVE","step_type":"agent_response","text_delta":"Half an"}}
a warning line
{"event":"step_update","step_update":{"state":"ACTIVE","step_type":"agent_response","text_delta":" answer"}}
{"event":"result","result":{"status":"ERROR","error":{"message":"authentication required"},"usage":{"total_tokens":10}}}
`
	usage, err := Agy{}.Format(strings.NewReader(stream), &out, "/work", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := "a warning line\nStopped: authentication required\nHalf an answer\n"; out.String() != want {
		t.Fatalf("output = %q, want %q", out.String(), want)
	}
	if usage == nil || usage.Tokens != 10 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestRecordAgentListsEveryAgentInAStep(t *testing.T) {
	path := filepath.Join(t.TempDir(), contract.UsageFile)
	clock := steppingClock()
	recordAgent(path, runnerv1.Agent{Name: "revise", ReportedOptions: runnerv1.ReportedOptions{Harness: "claude"}}, clock)
	addUsage(path, Usage{Tokens: 10, Cost: 0.5})
	recordAgent(path, runnerv1.Agent{Name: "review", ReportedOptions: runnerv1.ReportedOptions{Harness: "agy", Model: "gemini-4-neon-high"}}, clock)
	addUsage(path, Usage{Tokens: 5})
	usage := readUsage(path)
	want := []runnerv1.Agent{{Name: "revise", ReportedOptions: runnerv1.ReportedOptions{Harness: "claude"}, StartedAt: clockStart}, {Name: "review", ReportedOptions: runnerv1.ReportedOptions{Harness: "agy", Model: "gemini-4-neon-high"}, StartedAt: clockStart.Add(time.Second)}}
	if !reflect.DeepEqual(usage.Agents, want) || usage.Tokens != 15 || usage.Cost != 0.5 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestInstalledListsTheHarnessesOnPath(t *testing.T) {
	lookPath := func(name string) (string, error) {
		if name == "claude" || name == "agy" {
			return "/usr/local/bin/" + name, nil
		}
		return "", errors.New("not found")
	}
	if got := Installed(lookPath); strings.Join(got, ",") != "agy,claude" {
		t.Fatalf("installed = %v", got)
	}
}

func TestAStepShowsTheModelItsHarnessChoseAndAnUnknownCost(t *testing.T) {
	path := filepath.Join(t.TempDir(), contract.UsageFile)
	clock := steppingClock()
	recordAgent(path, runnerv1.Agent{Name: "implement", ReportedOptions: runnerv1.ReportedOptions{Harness: "claude"}}, clock)
	addUsage(path, Usage{Tokens: 10, Cost: 0.5, Model: "claude-opus-5-5"})
	recordAgent(path, runnerv1.Agent{Name: "review", ReportedOptions: runnerv1.ReportedOptions{Harness: "agy", Model: "gemini-4-neon-high"}}, clock)
	addUsage(path, Usage{Tokens: 5, CostUnknown: true, Model: "gemini-4-neon"})
	usage := readUsage(path)
	want := []runnerv1.Agent{{Name: "implement", ReportedOptions: runnerv1.ReportedOptions{Harness: "claude", Model: "claude-opus-5-5"}, StartedAt: clockStart}, {Name: "review", ReportedOptions: runnerv1.ReportedOptions{Harness: "agy", Model: "gemini-4-neon-high"}, StartedAt: clockStart.Add(time.Second)}}
	if !reflect.DeepEqual(usage.Agents, want) || usage.Tokens != 15 || usage.Cost != 0.5 || !usage.CostUnknown {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestAgentSaysWhenTheRunnersEnvironmentWinsOverItsEffort(t *testing.T) {
	const line = "effort high is overridden by CLAUDE_CODE_EFFORT_LEVEL=low in the runner's environment\n"
	for _, test := range []struct {
		effort, env string
		want        bool
	}{{"high", "low", true}, {"high", "high", false}, {"high", "", false}, {"", "low", false}} {
		t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", test.env)
		result, err := acpRun(t, Agent{Agent: contract.Agent{Name: "a", AgentOptions: contract.AgentOptions{Harness: "claude", Effort: test.effort}}}, "end_turn")
		if err != nil || strings.HasPrefix(result.stdout, line) != test.want {
			t.Errorf("effort %q, variable %q: err = %v, stdout = %q", test.effort, test.env, err, result.stdout)
		}
	}
}
