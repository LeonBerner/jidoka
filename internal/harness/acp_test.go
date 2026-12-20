package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// fakeACP names the turn the test binary plays when it runs as a fake ACP
// agent, and fakeACPLog where it writes what it received.
const (
	fakeACP    = "JIDOKA_FAKE_ACP"
	fakeACPLog = "JIDOKA_FAKE_ACP_LOG"
)

func TestMain(m *testing.M) {
	if turn := os.Getenv(fakeACP); turn != "" {
		os.Exit(playACPAgent(turn, os.Getenv(fakeACPLog)))
	}
	os.Exit(m.Run())
}

// effortOption is the option claude-agent-acp offers for a model that takes an
// effort.
const effortOption = `{"id":"effort","name":"Effort","category":"thought_level","type":"select","currentValue":"default"}`

type received struct {
	Args                string
	Cwd, System, Prompt string
	// Model is the config option set and its value, "model=<value>".
	Model string
	// Effort is the same for the effort option, and Advisor the advisorModel
	// in the session's settings.
	Effort, Advisor string
	// Permission is the option chosen for the permission it asked for, or
	// "cancelled".
	Permission string
	// Refused is the error code of its request for a file.
	Refused        int
	Executable     string
	SettingSources string
	Disallowed     string
	Cancelled      bool
	// BackgroundWait is the ceiling Claude Code was given on its wait for
	// background work, and AsyncTasks whether the client asked to hear of
	// that work.
	BackgroundWait string
	AsyncTasks     bool
}

// playACPAgent is a fake ACP agent. It answers like claude-agent-acp, and in
// the turn "end_turn" runs two commands, one of which fails, and recalls a
// memory. Some turns act in other ways:
//   - "max_tokens" stops short.
//   - "no_model" offers no model to choose and no effort.
//   - "late_effort" offers an effort only once a model is set.
//   - "old" is a version that cannot finish a turn with an advisor.
//   - "hang" answers the task only once it is cancelled.
//
// A model named "nonsense" is refused. The other turns support ACP in part:
//   - "silent" reports no usage.
//   - "allow_always" and "rejects" offer only those permissions.
//   - "needs_fs" fails without the client's files.
//   - "auth" needs a sign-in.
//   - "background" ends its turn with a background command that still runs,
//     when the client asked to hear of such work.
func playACPAgent(turn, logPath string) int {
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	got := received{Args: strings.Join(os.Args[1:], " "), Executable: os.Getenv("CLAUDE_CODE_EXECUTABLE"), BackgroundWait: os.Getenv("CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS")}
	save := func() {
		data, _ := json.Marshal(got)
		_ = os.WriteFile(logPath, data, 0o600)
	}
	defer save()
	send := func(message string, args ...any) { _ = out.Encode(json.RawMessage(fmt.Sprintf(message, args...))) }
	update := func(update string, args ...any) {
		send(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":`+update+`}}`, args...)
	}
	ask := func(options string) string {
		send(`{"jsonrpc":"2.0","id":0,"method":"session/request_permission","params":{"sessionId":"s1","toolCall":{"toolCallId":"t1"},"options":%s}}`, options)
		var permission struct {
			Result struct {
				Outcome struct{ Outcome, OptionID string }
			}
		}
		_ = in.Decode(&permission)
		if permission.Result.Outcome.OptionID == "" {
			return permission.Result.Outcome.Outcome
		}
		return permission.Result.Outcome.OptionID
	}
	// readFile asks the client for a file and returns the error code of its
	// answer.
	readFile := func() int {
		send(`{"jsonrpc":"2.0","id":1,"method":"fs/read_text_file","params":{"sessionId":"s1","path":"/etc/hosts"}}`)
		var refusal struct{ Error struct{ Code int } }
		_ = in.Decode(&refusal)
		return refusal.Error.Code
	}
	for i := range 300 {
		fmt.Fprintf(os.Stderr, "[session/create] sessionId=s1 phase=settings line=%d\n", i)
	}
	for {
		var request struct {
			ID     json.RawMessage
			Method string
			Params json.RawMessage
		}
		if in.Decode(&request) != nil {
			return 0
		}
		answer := func(result string, args ...any) {
			send(`{"jsonrpc":"2.0","id":%s,"result":`+result+`}`, append([]any{request.ID}, args...)...)
		}
		switch request.Method {
		case "initialize":
			// As claude-agent-acp reads the JetBrains AIR extension.
			var params struct {
				ClientCapabilities struct {
					Meta struct {
						Jetbrains struct {
							Air struct {
								Version      int
								Capabilities []string
							}
						}
					} `json:"_meta"`
				}
			}
			_ = json.Unmarshal(request.Params, &params)
			air := params.ClientCapabilities.Meta.Jetbrains.Air
			got.AsyncTasks = air.Version >= 1 && slices.Contains(air.Capabilities, "asyncTasks")
			version := "0.97.0"
			if turn == "old" {
				version = "0.96.0"
			}
			answer(`{"protocolVersion":1,"agentInfo":{"name":"fake","version":%q}}`, version)
		case "session/new":
			var params struct {
				Cwd  string
				Meta struct {
					SystemPrompt struct{ Append string }
					ClaudeCode   struct {
						Options struct {
							SettingSources, DisallowedTools []string
							Settings                        struct{ AdvisorModel string }
						}
					}
				} `json:"_meta"`
			}
			_ = json.Unmarshal(request.Params, &params)
			got.Cwd, got.System = params.Cwd, params.Meta.SystemPrompt.Append
			got.SettingSources = strings.Join(params.Meta.ClaudeCode.Options.SettingSources, ",")
			got.Disallowed = strings.Join(params.Meta.ClaudeCode.Options.DisallowedTools, ",")
			got.Advisor = params.Meta.ClaudeCode.Options.Settings.AdvisorModel
			if turn == "auth" {
				send(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"Authentication required"}}`, request.ID)
				continue
			}
			send(`{"jsonrpc":"2.0","method":"_auth/status_update","params":{}}`)
			model := `,{"id":"model","name":"Model","category":"model","type":"select","currentValue":"opus"}`
			switch turn {
			case "no_model":
				model = ""
			case "late_effort":
			default:
				model += "," + effortOption
			}
			answer(`{"sessionId":"s1","configOptions":[{"id":"mode","category":"mode","currentValue":"default"},{"id":"agent","currentValue":"default"}%s]}`, model)
		case "session/set_config_option":
			var params struct{ ConfigID, Value string }
			_ = json.Unmarshal(request.Params, &params)
			if set := params.ConfigID + "=" + params.Value; params.ConfigID == "effort" {
				got.Effort = set
			} else {
				got.Model = set
			}
			if params.Value == "nonsense" {
				send(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32603,"message":"Internal error","data":{"details":"Invalid value for config option model: nonsense"}}}`, request.ID)
				continue
			}
			if turn == "late_effort" {
				answer(`{"configOptions":[%s]}`, effortOption)
				continue
			}
			answer(`{"configOptions":[]}`)
		case "session/prompt":
			var params struct{ Prompt []struct{ Text string } }
			_ = json.Unmarshal(request.Params, &params)
			got.Prompt = params.Prompt[0].Text
			switch turn {
			case "hang":
				save()
				for !got.Cancelled {
					var message struct{ Method string }
					if in.Decode(&message) != nil {
						return 0
					}
					got.Cancelled = message.Method == "session/cancel"
				}
				answer(`{"stopReason":"cancelled"}`)
				continue
			case "silent":
				update(`{"sessionUpdate":"tool_call","toolCallId":"t1","title":"bash","kind":"execute","status":"pending","rawInput":{"cwd":%q}}`, got.Cwd)
				update(`{"sessionUpdate":"tool_call_update","toolCallId":"t1","title":"ls -a","kind":"execute","status":"in_progress","rawInput":{"command":"ls -a"}}`)
				update(`{"sessionUpdate":"tool_call_update","toolCallId":"t1","title":"ls -a","status":"completed"}`)
				update(`{"sessionUpdate":"agent_message_chunk","messageId":"m1","content":{"type":"text","text":"I looked."}}`)
				update(`{"sessionUpdate":"current_mode_update","currentModeId":"build"}`)
				update(`{"sessionUpdate":"available_commands_update","availableCommands":[]}`)
				answer(`{"stopReason":"end_turn"}`)
				continue
			case "allow_always":
				got.Permission = ask(`[{"optionId":"allow-always","kind":"allow_always"},{"optionId":"reject","kind":"reject_once"}]`)
				answer(`{"stopReason":"end_turn"}`)
				continue
			case "rejects":
				got.Permission = ask(`[{"optionId":"reject","kind":"reject_once"},{"optionId":"reject-always","kind":"reject_always"}]`)
				answer(`{"stopReason":"end_turn"}`)
				continue
			case "background":
				// A dev server still runs at the end of the turn. A build ended.
				if got.AsyncTasks {
					update(`{"sessionUpdate":"tool_call","toolCallId":"t1","name":"Bash","kind":"execute","title":"npm run dev","status":"pending","rawInput":{"command":"npm run dev","run_in_background":true}}`)
					update(`{"sessionUpdate":"async_task_spawned","asyncTaskId":"b1","name":"Start the dev server","taskType":"shell","description":"Start the dev server","showInTranscript":true,"canStop":true,"toolCallId":"t1"}`)
					update(`{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"completed","_meta":{"jetbrains":{"air":{"version":1,"asyncTasks":{"backgrounded":true}}}}}`)
					update(`{"sessionUpdate":"async_task_spawned","asyncTaskId":"b2","name":"Build","taskType":"shell","description":"Build","toolCallId":"t2"}`)
					update(`{"sessionUpdate":"async_task_progress","asyncTaskId":"b2","outputFilePath":"/tmp/b2.output"}`)
					update(`{"sessionUpdate":"async_task_state_update","asyncTaskId":"b2","state":"completed"}`)
				}
				update(`{"sessionUpdate":"usage_update","used":1,"size":1000,"cost":{"amount":0.01,"currency":"USD"}}`)
				answer(`{"stopReason":"end_turn"}`)
				continue
			case "usage_limit":
				// As claude-agent-acp says Claude Code hit its session limit.
				update(`{"sessionUpdate":"agent_message_chunk","messageId":"m1","content":{"type":"text","text":"You've hit your session limit · resets 3:45pm"}}`)
				send(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32603,"message":"Internal error"}}`, request.ID)
				continue
			case "needs_fs":
				got.Refused = readFile()
				send(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32603,"message":"Internal error","data":{"details":"could not read the repository"}}}`, request.ID)
				continue
			}
			cwd := got.Cwd
			update(`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"The user wants a file."}}`)
			update(`{"sessionUpdate":"agent_message_chunk","messageId":"m1","content":{"type":"text","text":"I'll write "}}`)
			update(`{"sessionUpdate":"agent_message_chunk","messageId":"m1","content":{"type":"text","text":"[out.txt](file://%s/out.txt)."}}`, cwd)
			update(`{"sessionUpdate":"tool_call","toolCallId":"t1","name":"Bash","kind":"execute","title":"Terminal","status":"pending","rawInput":{},"content":[]}`)
			update(`{"sessionUpdate":"tool_call_update","toolCallId":"t1","title":"echo hi > %s/out.txt","rawInput":{"command":"echo hi > out.txt"}}`, cwd)
			got.Permission = ask(`[{"optionId":"allow-with-updates","kind":"allow_always"},{"optionId":"allow-once","kind":"allow_once"},{"optionId":"reject","kind":"reject_once"}]`)
			got.Refused = readFile()
			update(`{"sessionUpdate":"tool_call","toolCallId":"t2","name":"Bash","kind":"execute","title":"go test ./...","status":"pending","rawInput":{"command":"go test ./..."}}`)
			update(`{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"completed","rawOutput":"(Bash completed with no output)"}`)
			update(`{"sessionUpdate":"usage_update","used":100,"size":1000,"_meta":{"_claude/model":"claude-haiku-5-5"}}`)
			update(`{"sessionUpdate":"tool_call_update","toolCallId":"t2","status":"failed","rawOutput":"Exit code 1\nFAIL","content":[{"type":"content","content":{"type":"text","text":"Exit code 1"}}]}`)
			update(`{"sessionUpdate":"tool_call","toolCallId":"t3","kind":"read","title":"Recalled 1 memory","status":"completed"}`)
			update(`{"sessionUpdate":"agent_message_chunk","messageId":"m2","content":{"type":"text","text":"Wrote it; "}}`)
			update(`{"sessionUpdate":"plan","entries":[]}`)
			update(`{"sessionUpdate":"agent_message_chunk","messageId":"m2","content":{"type":"text","text":"the tests fail."}}`)
			update(`{"sessionUpdate":"usage_update","used":120,"size":1000,"cost":{"amount":0.0123,"currency":"USD"},"_meta":{"_claude/model":"claude-haiku-5-5"}}`)
			answer(`{"stopReason":%q,"usage":{"inputTokens":4,"outputTokens":270,"cachedReadTokens":300,"cachedWriteTokens":200,"totalTokens":774}}`, map[bool]string{true: "max_tokens", false: "end_turn"}[turn == "max_tokens"])
		}
	}
}

type acpResult struct {
	code           int
	stdout, stderr string
	usage          Usage
	got            received
}

// The run's clock stands still.
func acpRun(t *testing.T, agent Agent, turn string) (acpResult, error) {
	t.Helper()
	dir := t.TempDir()
	logPath, usagePath := filepath.Join(dir, "received.json"), filepath.Join(dir, UsageFile)
	t.Setenv(fakeACP, turn)
	t.Setenv(fakeACPLog, logPath)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	lookPath := func(name string) (string, error) {
		switch name {
		case "claude-agent-acp":
			return self, nil
		case "claude":
			return "/runner/bin/claude", nil
		}
		return "", exec.ErrNotFound
	}
	ctx := t.Context()
	if turn == "hang" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 500*time.Millisecond)
		defer cancel()
	}
	var stdout, stderr bytes.Buffer
	code, runErr := agent.run(ctx, "Rules.", "Fix it.", 1500, &stdout, &stderr, usagePath, lookPath, func() time.Time { return clockStart })
	result := acpResult{code: code, stdout: stdout.String(), stderr: stderr.String(), usage: readUsage(usagePath)}
	if data, err := os.ReadFile(logPath); err == nil {
		_ = json.Unmarshal(data, &result.got)
	}
	return result, runErr
}

func TestAgentRunsAClaudeTurnThroughACP(t *testing.T) {
	result, err := acpRun(t, Agent{Name: "implement", Harness: "claude"}, "end_turn")
	if err != nil || result.code != 0 {
		t.Fatalf("code = %d, err = %v, stderr = %s", result.code, err, result.stderr)
	}
	want := strings.Join([]string{
		"Claude Code started with opus",
		"I'll write [out.txt](out.txt).",
		ActionPrefix + "Run echo hi > out.txt",
		ActionPrefix + "Run go test ./...",
		"  failed: Exit code 1",
		ActionPrefix + "Recalled 1 memory",
		"Wrote it; the tests fail.",
		"Finished in 0s, $0.01",
	}, "\n") + "\n"
	if result.stdout != want {
		t.Errorf("stdout =\n%s\nwant\n%s", result.stdout, want)
	}
	if result.stderr != "" {
		t.Errorf("a turn that ended showed the adapter's stderr: %q", result.stderr)
	}
	cwd, _ := os.Getwd()
	// The adapter runs the runner's Claude Code with only the runner's own
	// settings and no ceiling on its wait for background work. The
	// instructions add to its own. The agent may do what it asks to only
	// once, and it gets no file from Jidoka.
	if want := (received{Cwd: cwd, System: "Rules.", Prompt: "Fix it.", Permission: "allow-once", Refused: -32601, Executable: "/runner/bin/claude", SettingSources: "user", Disallowed: "ScheduleWakeup,CronCreate", BackgroundWait: "0", AsyncTasks: true}); result.got != want {
		t.Errorf("the agent received %+v\nwant %+v", result.got, want)
	}
	// Input counts the cache tokens, and CachedInput the ones read. The model is the one Claude Code says it
	// used, since the agent file left it to the harness.
	wantAgents := []runnerv1.Agent{{
		Name: "implement", Harness: "claude", Model: "claude-haiku-5-5",
		StartedAt: clockStart, EndedAt: clockStart,
		InputTokens: tokens(504), OutputTokens: tokens(270), CachedInputTokens: tokens(300), ContextTokens: 1500,
		Tools: []runnerv1.ToolCall{
			{Name: "Bash", StartedAt: clockStart, EndedAt: clockStart},
			{Name: "Bash", StartedAt: clockStart, EndedAt: clockStart, Failed: true},
			{Name: "read", StartedAt: clockStart, EndedAt: clockStart},
		},
	}}
	if usage := result.usage; !reflect.DeepEqual(usage.Agents, wantAgents) || usage.Tokens != 774 || usage.Cost != 0.0123 || usage.CostUnknown {
		t.Errorf("usage = %+v\nwant agents %+v", usage, wantAgents)
	}
}

func TestAgentSetsTheModelItsFileNames(t *testing.T) {
	result, err := acpRun(t, Agent{Name: "review", Harness: "claude", Model: "claude-opus-5-5"}, "end_turn")
	if err != nil || result.code != 0 || result.got.Model != "model=claude-opus-5-5" || !strings.HasPrefix(result.stdout, "Claude Code started with claude-opus-5-5\n") {
		t.Fatalf("code = %d, err = %v, model set = %q, stdout = %q", result.code, err, result.got.Model, result.stdout)
	}
}

// The effort is set on the options the session has after its model is set,
// since the levels depend on the model.
func TestAgentSetsItsEffortAndAdvisorThroughACP(t *testing.T) {
	agent := Agent{Name: "review", Harness: "claude", Model: "claude-opus-5-5", Effort: "high", Advisor: "opus"}
	for _, turn := range []string{"end_turn", "late_effort"} {
		result, err := acpRun(t, agent, turn)
		if got := result.got; err != nil || result.code != 0 || got.Effort != "effort=high" || got.Advisor != "opus" || got.SettingSources != "user" {
			t.Errorf("%s: code = %d, err = %v, received %+v", turn, result.code, err, got)
		}
		if agents := result.usage.Agents; len(agents) != 1 || agents[0].Effort != "high" || agents[0].Advisor != "opus" {
			t.Errorf("%s: usage = %+v", turn, agents)
		}
	}
	if options := acpAdapters["claude"].claudeOptions; options["settings"] != nil {
		t.Errorf("one turn's advisor stayed for the next: %v", options)
	}
	result, err := acpRun(t, agent, "old")
	if result.code != 1 || err == nil || !strings.Contains(err.Error(), `version "0.96.0" cannot finish a turn that consults an advisor; update it to 0.97.0 or later`) || result.got.Prompt != "" {
		t.Errorf("an old adapter: code = %d, err = %v, prompt = %q", result.code, err, result.got.Prompt)
	}
	if result, err := acpRun(t, Agent{Name: "review", Harness: "claude", Effort: "high"}, "old"); err != nil || result.code != 0 {
		t.Errorf("an old adapter without an advisor: code = %d, err = %v", result.code, err)
	}
	result, err = acpRun(t, Agent{Name: "review", Harness: "claude", Effort: "high"}, "no_model")
	if result.code != 1 || err == nil || !strings.Contains(err.Error(), `it offers no choice of effort for this model, so it cannot run at "high"`) {
		t.Errorf("no effort option: code = %d, err = %v", result.code, err)
	}
}

func TestAgentFailsOnAModelItCannotSet(t *testing.T) {
	result, err := acpRun(t, Agent{Name: "review", Harness: "claude", Model: "nonsense"}, "end_turn")
	if result.code != 1 || err == nil || !strings.Contains(err.Error(), `set the model to "nonsense": Invalid value for config option model: nonsense`) {
		t.Fatalf("code = %d, err = %v", result.code, err)
	}
	if agents := result.usage.Agents; len(agents) != 1 || agents[0].EndedAt.IsZero() {
		t.Errorf("a failed agent did not end in the usage file: %+v", result.usage)
	}
	result, err = acpRun(t, Agent{Name: "review", Harness: "claude", Model: "opus"}, "no_model")
	if result.code != 1 || err == nil || !strings.Contains(err.Error(), "offers no choice of model") {
		t.Fatalf("no model option: code = %d, err = %v", result.code, err)
	}
}

// A turn that stops short fails the step and shows the end of what the
// adapter logged. It names what the agent asked for that Jidoka does not
// offer.
func TestAgentFailsATurnThatStopsShort(t *testing.T) {
	result, err := acpRun(t, Agent{Name: "implement", Harness: "claude"}, "max_tokens")
	if result.code != 1 || err == nil || !strings.Contains(err.Error(), `it asked for "fs/read_text_file", which Jidoka does not offer`) {
		t.Fatalf("code = %d, err = %v", result.code, err)
	}
	if !strings.HasSuffix(result.stdout, "\nStopped (max_tokens) after 0s, $0.01\n") {
		t.Errorf("stdout = %q", result.stdout)
	}
	if stderr := result.stderr; len(stderr) > acpStderrTail || !strings.HasPrefix(stderr, "[session/create]") || !strings.HasSuffix(stderr, "line=299\n") {
		t.Errorf("stderr holds %d bytes, from %q to %q", len(stderr), stderr[:min(len(stderr), 40)], stderr[max(0, len(stderr)-40):])
	}
	if result.usage.Tokens != 774 {
		t.Errorf("usage = %+v", result.usage)
	}
}

// A stopped step asks the agent to cancel its turn, and the agent that ends
// it is not killed.
func TestAStoppedStepCancelsTheAgentsTurn(t *testing.T) {
	started := time.Now()
	result, err := acpRun(t, Agent{Name: "implement", Harness: "claude"}, "hang")
	if result.code != 1 || !errors.Is(err, context.DeadlineExceeded) || result.got.Prompt != "Fix it." || !result.got.Cancelled {
		t.Fatalf("code = %d, err = %v, received = %+v", result.code, err, result.got)
	}
	if !strings.HasSuffix(result.stdout, "\nStopped (cancelled) after 0s, cost unknown\n") {
		t.Errorf("stdout = %q", result.stdout)
	}
	if took := time.Since(started); took > acpExitWait {
		t.Fatalf("took %s", took)
	}
}

// acpAgent is an acp agent whose program is this test binary, the fake ACP
// agent, started with args.
func acpAgent(t *testing.T, args, model string) (Agent, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	front := "harness: acp\ncommand: " + self + " " + args + "\n"
	if model != "" {
		front += "model: " + model + "\n"
	}
	agent, err := ParseAgent("review", "---\n"+front+"---\nReview.\n")
	if err != nil {
		t.Fatal(err)
	}
	return agent, filepath.Base(self)
}

// An acp agent runs the program its file names, with its arguments. Its
// instructions come first in the prompt, with no Claude Code options. An
// agent that reports no usage records the model it ran and an unknown cost,
// never a cost of nothing, and its log says so. A call shows under the title
// it runs with, not the one it had while pending. Updates the client does not
// know show no line.
func TestAgentRunsAnACPAgentItsFileNames(t *testing.T) {
	agent, program := acpAgent(t, "acp --stdio", "")
	result, err := acpRun(t, agent, "silent")
	if err != nil || result.code != 0 {
		t.Fatalf("code = %d, err = %v, stderr = %s", result.code, err, result.stderr)
	}
	if want := program + " (ACP) started with opus\n" + ActionPrefix + "Run ls -a\nI looked.\nFinished in 0s, cost unknown\n"; result.stdout != want {
		t.Errorf("stdout =\n%s\nwant\n%s", result.stdout, want)
	}
	if got := result.got; got.Args != "acp --stdio" || got.Prompt != "Rules.\n\n# The task\n\nFix it." || got.System != "" || got.SettingSources != "" || got.Model != "" {
		t.Errorf("the agent received %+v", got)
	}
	wantAgents := []runnerv1.Agent{{
		Name: "review", Harness: "acp:" + program, Model: "opus", StartedAt: clockStart, EndedAt: clockStart, ContextTokens: 1500,
		Tools: []runnerv1.ToolCall{{Name: "execute", StartedAt: clockStart, EndedAt: clockStart}},
	}}
	if usage := result.usage; !reflect.DeepEqual(usage.Agents, wantAgents) || usage.Tokens != 0 || usage.Cost != 0 || !usage.CostUnknown {
		t.Errorf("usage = %+v\nwant agents %+v", usage, wantAgents)
	}
}

// An agent with no model option runs a file that names no model, and fails
// one that names a model.
func TestAnACPAgentWithoutAModelRunsOnlyAFileWithoutOne(t *testing.T) {
	agent, program := acpAgent(t, "acp", "")
	result, err := acpRun(t, agent, "no_model")
	if err != nil || result.code != 0 || !strings.HasPrefix(result.stdout, program+" (ACP) started\n") {
		t.Fatalf("code = %d, err = %v, stdout = %q", result.code, err, result.stdout)
	}
	if agents := result.usage.Agents; len(agents) != 1 || agents[0].Model != "" {
		t.Errorf("an agent with no model recorded one: %+v", agents)
	}
	agent, _ = acpAgent(t, "acp", "anthropic/claude-sonnet-4-5")
	result, err = acpRun(t, agent, "no_model")
	if result.code != 1 || err == nil || !strings.Contains(err.Error(), `it offers no choice of model, so it cannot run "anthropic/claude-sonnet-4-5"`) {
		t.Fatalf("code = %d, err = %v", result.code, err)
	}
}

// A headless agent is allowed what it asks for once, and always only when it
// offers nothing else. It is never rejected. With only rejects offered, the
// call is cancelled and the turn goes on.
func TestAgentAllowsAlwaysOnlyWhenItIsAllThatIsOffered(t *testing.T) {
	agent, _ := acpAgent(t, "acp", "")
	for turn, want := range map[string]string{"allow_always": "allow-always", "rejects": "cancelled"} {
		result, err := acpRun(t, agent, turn)
		if err != nil || result.code != 0 || result.got.Permission != want {
			t.Errorf("%s: code = %d, err = %v, chose %q, want %q", turn, result.code, err, result.got.Permission, want)
		}
	}
}

// An agent that needs the client's files is refused them, and the error of
// the turn that fails names what it asked for.
func TestAFailedTurnNamesWhatTheAgentAskedFor(t *testing.T) {
	agent, program := acpAgent(t, "acp", "")
	result, err := acpRun(t, agent, "needs_fs")
	if result.code != 1 || result.got.Refused != -32601 || err == nil {
		t.Fatalf("code = %d, refused with %d, err = %v", result.code, result.got.Refused, err)
	}
	if want := program + `: send the task: could not read the repository; it asked for "fs/read_text_file", which Jidoka does not offer`; !strings.HasSuffix(err.Error(), want) {
		t.Errorf("err = %v, want it to end %q", err, want)
	}
}

// Jidoka never signs an agent in. One that needs it fails the step with what a
// person can do, and spent nothing.
func TestAnAgentThatNeedsASignInSaysHow(t *testing.T) {
	agent, program := acpAgent(t, "acp", "")
	result, err := acpRun(t, agent, "auth")
	if result.code != 1 || err == nil || !strings.Contains(err.Error(), "sign in to "+program+" on the runner, or set its key in the runner's env: Authentication required") {
		t.Fatalf("code = %d, err = %v", result.code, err)
	}
	if result.usage.CostUnknown {
		t.Errorf("an agent that never got the task has an unknown cost: %+v", result.usage)
	}
}

// Without its adapter on PATH, or with a command in the agent file, Claude
// Code runs its own command line, whose stream the formatter reads.
func TestAgentRunsTheHarnessCommandLineWithoutAnAdapter(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf '%s\\n' '" + `{"type":"system","subtype":"init","model":"claude-sonnet"}` + "' '" +
		`{"type":"result","subtype":"success","num_turns":1,"duration_ms":1000,"total_cost_usd":0.01,"usage":{"input_tokens":3,"output_tokens":4}}` + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(fakeACP, "end_turn")
	adapterFound := func(string) (string, error) { return self, nil }
	for _, test := range []struct {
		name     string
		agent    Agent
		lookPath func(string) (string, error)
	}{
		{"no adapter", Agent{Name: "implement", Harness: "claude"}, exec.LookPath},
		{"a command", Agent{Name: "implement", Harness: "claude", Program: filepath.Join(bin, "claude")}, adapterFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			usagePath := filepath.Join(t.TempDir(), UsageFile)
			var stdout bytes.Buffer
			code, err := test.agent.Run(t.Context(), "Rules.", "Fix it.", 0, &stdout, &bytes.Buffer{}, usagePath, test.lookPath)
			if err != nil || code != 0 {
				t.Fatalf("code = %d, err = %v", code, err)
			}
			if want := "Claude Code started with claude-sonnet\nFinished after 1 turns in 1s, $0.01\n"; stdout.String() != want {
				t.Fatalf("stdout = %q, want %q", stdout.String(), want)
			}
			if usage := readUsage(usagePath); len(usage.Agents) != 1 || usage.Agents[0].Model != "claude-sonnet" || usage.Tokens != 7 {
				t.Fatalf("usage = %+v", usage)
			}
		})
	}
}

// Claude Code waits on background work as long as the step lets it. A command
// that still runs when the turn ends dies with the adapter. A dev server that
// still runs then is normal, so the step passes and the log names it.
func TestACPNamesBackgroundCommandsCutOffAtTheEndOfTheTurn(t *testing.T) {
	result, err := acpRun(t, Agent{Name: "implement", Harness: "claude"}, "background")
	if err != nil || result.code != 0 {
		t.Fatalf("code = %d, err = %v, stderr = %s", result.code, err, result.stderr)
	}
	want := strings.Join([]string{
		"Claude Code started with opus",
		ActionPrefix + "Run npm run dev",
		"Finished in 0s, $0.01",
		`  cut off: background command "Start the dev server"`,
		"",
	}, "\n")
	if result.stdout != want {
		t.Fatalf("got:\n%s\nwant:\n%s", result.stdout, want)
	}
	if !result.got.AsyncTasks || result.got.BackgroundWait != "0" {
		t.Fatalf("received = %+v", result.got)
	}
}
