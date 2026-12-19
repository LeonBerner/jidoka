package harness

import (
	"bytes"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func TestParseAgentReadsFrontMatterAndPrompt(t *testing.T) {
	agent, err := ParseAgent("review", "---\r\nharness: codex\r\nmodel: gpt-5\r\neffort: ultra\r\ncommand: /opt/bin/codex\r\n---\r\nReview the branch.\r\n")
	if err != nil {
		t.Fatal(err)
	}
	if want := (Agent{Name: "review", Harness: "codex", Model: "gpt-5", Effort: "ultra", Program: "/opt/bin/codex", Prompt: "Review the branch."}); !reflect.DeepEqual(agent, want) {
		t.Fatalf("agent = %+v", agent)
	}
	args, stdin, _ := agent.command(Request{System: "Rules.", Prompt: "Fix it.", Model: agent.Model})
	if args[0] != "/opt/bin/codex" || !slices.Contains(args, "gpt-5") || stdin != "Rules.\n\n# The task\n\nFix it." {
		t.Fatalf("args = %q, stdin = %q", args, stdin)
	}
	for front, want := range map[string]Agent{
		"harness: claude\neffort: xhigh\nadvisor: claude-opus-5-5": {Name: "a", Harness: "claude", Effort: "xhigh", Advisor: "claude-opus-5-5", Prompt: "Do it."},
		// YAML reads off as a boolean where one is wanted.
		"harness: pi\neffort: off": {Name: "a", Harness: "pi", Effort: "off", Prompt: "Do it."},
		// An acp agent names its levels only once it runs.
		"harness: acp\ncommand: opencode\neffort: turbo": {Name: "a", Harness: "acp:opencode", Effort: "turbo", Program: "opencode", Prompt: "Do it."},
	} {
		if agent, err := ParseAgent("a", "---\n"+front+"\n---\nDo it.\n"); err != nil || !reflect.DeepEqual(agent, want) {
			t.Errorf("%q: agent = %+v, err = %v", front, agent, err)
		}
	}
}

// An acp agent's command is its program and the arguments that make it speak
// ACP, and its harness is acp:<program>, which a runner offers.
func TestParseAgentReadsAnACPAgentsCommand(t *testing.T) {
	for _, test := range []struct {
		command string
		want    Agent
	}{
		{"opencode acp", Agent{Name: "review", Harness: "acp:opencode", Model: "anthropic/claude-sonnet-4-5", Program: "opencode", Args: []string{"acp"}, Prompt: "Review."}},
		{" /opt/bin/gemini   --experimental-acp ", Agent{Name: "review", Harness: "acp:gemini", Model: "anthropic/claude-sonnet-4-5", Program: "/opt/bin/gemini", Args: []string{"--experimental-acp"}, Prompt: "Review."}},
		{"my-agent", Agent{Name: "review", Harness: "acp:my-agent", Model: "anthropic/claude-sonnet-4-5", Program: "my-agent", Prompt: "Review."}},
	} {
		agent, err := ParseAgent("review", "---\nharness: acp\ncommand: "+test.command+"\nmodel: anthropic/claude-sonnet-4-5\n---\nReview.\n")
		if err != nil || !reflect.DeepEqual(agent, test.want) {
			t.Errorf("command %q: agent = %+v, err = %v", test.command, agent, err)
		}
	}
}

func TestParseAgentRejectsBadFiles(t *testing.T) {
	for _, test := range []struct{ name, body, want string }{
		{"no front matter", "Review.\n", "must start with ---"},
		{"unclosed", "---\nharness: claude\nReview.\n", "not closed"},
		{"no harness", "---\nmodel: x\n---\nReview.\n", "harness must be one of acp, agy, claude, codex, pi"},
		{"unknown harness", "---\nharness: gemini\n---\nReview.\n", `not "gemini"`},
		{"an acp agent's name", "---\nharness: acp:opencode\ncommand: opencode acp\n---\nReview.\n", `not "acp:opencode"`},
		{"acp without a command", "---\nharness: acp\n---\nReview.\n", "harness acp needs command:"},
		{"acp with a blank command", "---\nharness: acp\ncommand: '  '\n---\nReview.\n", "harness acp needs command:"},
		{"acp with a program no runner can offer", "---\nharness: acp\ncommand: /opt/bin/open+code acp\n---\nReview.\n", `the program in "acp:open+code" must be a plain name`},
		{"unknown key", "---\nharness: claude\nsteps: 3\n---\nReview.\n", "steps"},
		{"unknown effort", "---\nharness: claude\neffort: ultra\n---\nReview.\n", `effort on harness claude must be one of low, medium, high, xhigh, max, not "ultra"`},
		{"an effort that is no word", "---\nharness: acp\ncommand: opencode\neffort: --high\n---\nReview.\n", "effort must be one word"},
		{"effort on a harness without one", "---\nharness: agy\neffort: high\n---\nReview.\n", "harness agy has no effort setting"},
		{"advisor on a harness without one", "---\nharness: codex\nadvisor: opus\n---\nReview.\n", "harness codex has no advisor setting"},
		{"advisor on an acp agent", "---\nharness: acp\ncommand: opencode\nadvisor: opus\n---\nReview.\n", "harness acp has no advisor setting"},
		{"an advisor that is no model", "---\nharness: claude\nadvisor: --opus\n---\nReview.\n", "advisor must be letters"},
		{"empty prompt", "---\nharness: claude\n---\n\n", "prompt after the front matter is empty"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := ParseAgent("a", test.body); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestEachHarnessBuildsItsCommand(t *testing.T) {
	request := Request{System: "Rules.", Prompt: "Fix it.", Model: "m"}
	for _, test := range []struct {
		harness string
		args    []string
		stdin   string
		env     []string
	}{
		// Claude Code waits for background work as long as the step lets it,
		// and cannot schedule a wake-up that holds a finished run open.
		{"claude", []string{"claude", "--print", "--verbose", "--output-format", "stream-json", "--dangerously-skip-permissions", "--setting-sources", "user", "--disallowedTools", "ScheduleWakeup,CronCreate", "--append-system-prompt", "Rules.", "--model", "m"}, "Fix it.", []string{"CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=0"}},
		{"codex", []string{"codex", "exec", "--json", "--skip-git-repo-check", "--dangerously-bypass-approvals-and-sandbox", "--model", "m", "-"}, "Rules.\n\n# The task\n\nFix it.", nil},
		{"pi", []string{"pi", "--print", "--mode", "json", "--no-session", "--append-system-prompt", "Rules.", "--model", "m", "--", "Fix it."}, "", nil},
		{"agy", []string{"agy", "--print", "Rules.\n\n# The task\n\nFix it.", "--output-format", "stream-json", "--dangerously-skip-permissions", "--model", "m"}, "", nil},
	} {
		args, stdin, env := Agent{Harness: test.harness}.command(request)
		if !slices.Equal(args, test.args) || stdin != test.stdin || !slices.Equal(env, test.env) {
			t.Errorf("%s: args = %q, stdin = %q, env = %q", test.harness, args, stdin, env)
		}
	}
	if got := strings.Join(Names(), ","); got != "agy,claude,codex,pi" {
		t.Errorf("a runner looks for %s", got)
	}
	// Each harness takes an effort as a flag of its own, before Codex's - and
	// Pi's --, and an empty one adds nothing.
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
		if args, _, _ := (Agent{Harness: name}).command(with); !strings.HasSuffix(strings.Join(args, " "), want) {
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
		ActionPrefix + "Run go test ./...",
		"  failed with status 1",
		ActionPrefix + "Edit upload.go",
		ActionPrefix + "Use linear get_issue",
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
		ActionPrefix + "Read upload.go",
		ActionPrefix + "Run go test ./...",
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
		ActionPrefix + "Run go test ./...",
		"  failed with status 1",
		ActionPrefix + "Edit upload.go",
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
	// Text cut off by a failure is kept, and an unknown line between its
	// pieces does not lose it.
	if want := "a warning line\nStopped: authentication required\nHalf an answer\n"; out.String() != want {
		t.Fatalf("output = %q, want %q", out.String(), want)
	}
	if usage == nil || usage.Tokens != 10 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestRecordAgentListsEveryAgentInAStep(t *testing.T) {
	path := filepath.Join(t.TempDir(), UsageFile)
	clock := steppingClock()
	recordAgent(path, runnerv1.Agent{Name: "revise", Harness: "claude"}, clock)
	addUsage(path, Usage{Tokens: 10, Cost: 0.5})
	recordAgent(path, runnerv1.Agent{Name: "review", Harness: "agy", Model: "gemini-4-neon-high"}, clock)
	addUsage(path, Usage{Tokens: 5})
	usage := readUsage(path)
	want := []runnerv1.Agent{{Name: "revise", Harness: "claude", StartedAt: clockStart}, {Name: "review", Harness: "agy", Model: "gemini-4-neon-high", StartedAt: clockStart.Add(time.Second)}}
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

// An agent that left its model to the harness shows the model the harness
// started with, and a harness with no cost marks the step's cost unknown.
func TestAStepShowsTheModelItsHarnessChoseAndAnUnknownCost(t *testing.T) {
	path := filepath.Join(t.TempDir(), UsageFile)
	clock := steppingClock()
	recordAgent(path, runnerv1.Agent{Name: "implement", Harness: "claude"}, clock)
	addUsage(path, Usage{Tokens: 10, Cost: 0.5, Model: "claude-opus-5-5"})
	recordAgent(path, runnerv1.Agent{Name: "review", Harness: "agy", Model: "gemini-4-neon-high"}, clock)
	addUsage(path, Usage{Tokens: 5, CostUnknown: true, Model: "gemini-4-neon"})
	usage := readUsage(path)
	want := []runnerv1.Agent{{Name: "implement", Harness: "claude", Model: "claude-opus-5-5", StartedAt: clockStart}, {Name: "review", Harness: "agy", Model: "gemini-4-neon-high", StartedAt: clockStart.Add(time.Second)}}
	if !reflect.DeepEqual(usage.Agents, want) || usage.Tokens != 15 || usage.Cost != 0.5 || !usage.CostUnknown {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestAgentOverrideAndMergeOverride(t *testing.T) {
	base := Agent{Name: "review", Harness: "codex", Model: "gpt-5", Program: "/opt/codex", Prompt: "Review."}

	same, err := base.Override(Override{})
	if err != nil || !reflect.DeepEqual(same, base) {
		t.Fatalf("no override: %+v, err = %v", same, err)
	}

	modelOnly, err := base.Override(Override{Model: "gpt-5-mini"})
	if err != nil || modelOnly.Harness != "codex" || modelOnly.Model != "gpt-5-mini" || modelOnly.Program != "/opt/codex" {
		t.Fatalf("model only: %+v, err = %v", modelOnly, err)
	}

	sameHarness, err := base.Override(Override{Harness: "codex"})
	if err != nil || !reflect.DeepEqual(sameHarness, base) {
		t.Fatalf("same harness: %+v, err = %v", sameHarness, err)
	}

	effort, err := base.Override(Override{Effort: "high"})
	if err != nil || effort.Effort != "high" || effort.Model != "gpt-5" || effort.Program != "/opt/codex" {
		t.Fatalf("effort only: %+v, err = %v", effort, err)
	}

	// An override is refused when the harness it meets does not take it, and
	// switching harness clears what the last one took.
	if _, err := base.Override(Override{Advisor: "opus"}); err == nil || !strings.Contains(err.Error(), "harness codex has no advisor setting") {
		t.Fatalf("advisor on codex: err = %v", err)
	}
	advised := Agent{Name: "a", Harness: "claude", Model: "sonnet", Effort: "max", Advisor: "opus", Prompt: "P"}
	if _, err := advised.Override(Override{Effort: "ultra"}); err == nil || !strings.Contains(err.Error(), "effort on harness claude must be one of") {
		t.Fatalf("ultra on claude: err = %v", err)
	}
	if got, err := advised.Override(Override{Harness: "agy"}); err != nil || !reflect.DeepEqual(got, Agent{Name: "a", Harness: "agy", Prompt: "P"}) {
		t.Fatalf("switched harness should clear effort and advisor: %+v, err = %v", got, err)
	}

	switchedNoModel, err := base.Override(Override{Harness: "agy"})
	if err != nil || switchedNoModel.Harness != "agy" || switchedNoModel.Model != "" || switchedNoModel.Program != "" {
		t.Fatalf("switched harness without model should clear model and program: %+v, err = %v", switchedNoModel, err)
	}

	switchedWithModel, err := base.Override(Override{Harness: "agy", Model: "gemini-4-neon-high"})
	if err != nil || switchedWithModel.Harness != "agy" || switchedWithModel.Model != "gemini-4-neon-high" || switchedWithModel.Program != "" {
		t.Fatalf("switched harness with model: %+v, err = %v", switchedWithModel, err)
	}

	if _, err := base.Override(Override{Harness: "bogus"}); err == nil || !strings.Contains(err.Error(), `not "bogus"`) {
		t.Fatalf("invalid harness error = %v", err)
	}

	// An override has no command to give an acp agent, and an acp agent
	// switched to a native harness loses its command.
	for _, name := range []string{"acp", "acp:opencode"} {
		if _, err := base.Override(Override{Harness: name}); err == nil || !strings.Contains(err.Error(), "an override cannot switch to "+name) {
			t.Errorf("override to %s: err = %v", name, err)
		}
		if err := ValidateOverride(Override{Harness: name}); err == nil {
			t.Errorf("ValidateOverride(%q) passed", name)
		}
	}
	acp := Agent{Name: "review", Harness: "acp:opencode", Model: "anthropic/claude-sonnet-4-5", Program: "opencode", Args: []string{"acp"}, Prompt: "Review."}
	switched, err := acp.Override(Override{Harness: "codex"})
	if want := (Agent{Name: "review", Harness: "codex", Prompt: "Review."}); err != nil || !reflect.DeepEqual(switched, want) {
		t.Fatalf("acp agent switched to codex: %+v, err = %v", switched, err)
	}

	neon := Override{Harness: "agy", Model: "gemini-4-neon-high"}
	opus := Override{Harness: "claude", Model: "opus", Effort: "high", Advisor: "fable"}
	for _, test := range []struct{ base, over, want Override }{
		{Override{}, neon, neon},
		{neon, Override{}, neon},
		{neon, Override{Model: "gemini-4-flash"}, Override{Harness: "agy", Model: "gemini-4-flash"}},
		{neon, Override{Harness: "agy"}, neon},
		{neon, Override{Harness: "claude"}, Override{Harness: "claude"}},
		{neon, opus, opus},
		{Override{Model: "opus"}, Override{Harness: "agy"}, Override{Harness: "agy"}},
		{opus, Override{Effort: "low"}, Override{Harness: "claude", Model: "opus", Effort: "low", Advisor: "fable"}},
		{opus, Override{Harness: "claude", Advisor: "opus"}, Override{Harness: "claude", Model: "opus", Effort: "high", Advisor: "opus"}},
		{opus, Override{Harness: "codex", Effort: "ultra"}, Override{Harness: "codex", Effort: "ultra"}},
	} {
		if got := MergeOverride(test.base, test.over); got != test.want {
			t.Errorf("MergeOverride(%+v, %+v) = %+v, want %+v", test.base, test.over, got, test.want)
		}
	}
}

// Claude Code lets its variable win over the effort Jidoka asks for, so the
// step's log says so before the agent starts.
func TestAgentSaysWhenTheRunnersEnvironmentWinsOverItsEffort(t *testing.T) {
	const line = "effort high is overridden by CLAUDE_CODE_EFFORT_LEVEL=low in the runner's environment\n"
	for _, test := range []struct {
		effort, env string
		want        bool
	}{{"high", "low", true}, {"high", "high", false}, {"high", "", false}, {"", "low", false}} {
		t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", test.env)
		result, err := acpRun(t, Agent{Name: "a", Harness: "claude", Effort: test.effort}, "end_turn")
		if err != nil || strings.HasPrefix(result.stdout, line) != test.want {
			t.Errorf("effort %q, variable %q: err = %v, stdout = %q", test.effort, test.env, err, result.stdout)
		}
	}
}
