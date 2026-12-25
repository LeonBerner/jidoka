package contract

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseAgentReadsFrontMatterAndPrompt(t *testing.T) {
	agent, err := ParseAgent("review", "---\r\nharness: codex\r\nmodel: gpt-5\r\neffort: ultra\r\ncommand: /opt/bin/codex\r\n---\r\nReview the branch.\r\n")
	if err != nil {
		t.Fatal(err)
	}
	if want := (Agent{Name: "review", AgentOptions: AgentOptions{Harness: "codex", Model: "gpt-5", Effort: "ultra"}, Program: "/opt/bin/codex", Prompt: "Review the branch."}); !reflect.DeepEqual(agent, want) {
		t.Fatalf("agent = %+v", agent)
	}
	for front, want := range map[string]Agent{
		"harness: claude\neffort: xhigh\nadvisor: claude-opus-5-5": {Name: "a", AgentOptions: AgentOptions{Harness: "claude", Effort: "xhigh", Advisor: "claude-opus-5-5"}, Prompt: "Do it."},
		// YAML reads off as a boolean where one is wanted.
		"harness: pi\neffort: off": {Name: "a", AgentOptions: AgentOptions{Harness: "pi", Effort: "off"}, Prompt: "Do it."},
		// An acp agent names its levels only once it runs.
		"harness: acp\ncommand: opencode\neffort: turbo": {Name: "a", AgentOptions: AgentOptions{Harness: "acp:opencode", Effort: "turbo"}, Program: "opencode", Prompt: "Do it."},
	} {
		if agent, err := ParseAgent("a", "---\n"+front+"\n---\nDo it.\n"); err != nil || !reflect.DeepEqual(agent, want) {
			t.Errorf("%q: agent = %+v, err = %v", front, agent, err)
		}
	}
}

func TestParseAgentReadsAnACPAgentsCommand(t *testing.T) {
	for _, test := range []struct {
		command string
		want    Agent
	}{
		{"opencode acp", Agent{Name: "review", AgentOptions: AgentOptions{Harness: "acp:opencode", Model: "anthropic/claude-sonnet-4-5"}, Program: "opencode", Args: []string{"acp"}, Prompt: "Review."}},
		{" /opt/bin/gemini   --experimental-acp ", Agent{Name: "review", AgentOptions: AgentOptions{Harness: "acp:gemini", Model: "anthropic/claude-sonnet-4-5"}, Program: "/opt/bin/gemini", Args: []string{"--experimental-acp"}, Prompt: "Review."}},
		{"my-agent", Agent{Name: "review", AgentOptions: AgentOptions{Harness: "acp:my-agent", Model: "anthropic/claude-sonnet-4-5"}, Program: "my-agent", Prompt: "Review."}},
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

func TestTheErrorForAnUnknownKeyListsTheKeysOfAnAgentFile(t *testing.T) {
	const want = "front matter: yaml: unmarshal errors:\n  line 2: field steps not found in type struct { " +
		`Harness string "yaml:\"harness\""; Model string "yaml:\"model\""; Effort string "yaml:\"effort\""; Advisor string "yaml:\"advisor\""; Command string "yaml:\"command\"" }`
	if _, err := ParseAgent("a", "---\nharness: claude\nsteps: 3\n---\nReview.\n"); err == nil || err.Error() != want {
		t.Fatalf("error = %v\nwant    %s", err, want)
	}
}

func TestAnAgentTakesOtherOptions(t *testing.T) {
	base := Agent{Name: "review", AgentOptions: AgentOptions{Harness: "codex", Model: "gpt-5"}, Program: "/opt/codex", Prompt: "Review."}

	same, err := base.WithOptions(AgentOptions{})
	if err != nil || !reflect.DeepEqual(same, base) {
		t.Fatalf("no override: %+v, err = %v", same, err)
	}

	modelOnly, err := base.WithOptions(AgentOptions{Model: "gpt-5-mini"})
	if err != nil || modelOnly.Harness != "codex" || modelOnly.Model != "gpt-5-mini" || modelOnly.Program != "/opt/codex" {
		t.Fatalf("model only: %+v, err = %v", modelOnly, err)
	}

	sameHarness, err := base.WithOptions(AgentOptions{Harness: "codex"})
	if err != nil || !reflect.DeepEqual(sameHarness, base) {
		t.Fatalf("same harness: %+v, err = %v", sameHarness, err)
	}

	effort, err := base.WithOptions(AgentOptions{Effort: "high"})
	if err != nil || effort.Effort != "high" || effort.Model != "gpt-5" || effort.Program != "/opt/codex" {
		t.Fatalf("effort only: %+v, err = %v", effort, err)
	}

	if _, err := base.WithOptions(AgentOptions{Advisor: "opus"}); err == nil || !strings.Contains(err.Error(), "harness codex has no advisor setting") {
		t.Fatalf("advisor on codex: err = %v", err)
	}
	advised := Agent{Name: "a", AgentOptions: AgentOptions{Harness: "claude", Model: "sonnet", Effort: "max", Advisor: "opus"}, Prompt: "P"}
	if _, err := advised.WithOptions(AgentOptions{Effort: "ultra"}); err == nil || !strings.Contains(err.Error(), "effort on harness claude must be one of") {
		t.Fatalf("ultra on claude: err = %v", err)
	}
	if got, err := advised.WithOptions(AgentOptions{Harness: "agy"}); err != nil || !reflect.DeepEqual(got, Agent{Name: "a", AgentOptions: AgentOptions{Harness: "agy"}, Prompt: "P"}) {
		t.Fatalf("switched harness should clear effort and advisor: %+v, err = %v", got, err)
	}

	switchedNoModel, err := base.WithOptions(AgentOptions{Harness: "agy"})
	if err != nil || switchedNoModel.Harness != "agy" || switchedNoModel.Model != "" || switchedNoModel.Program != "" {
		t.Fatalf("switched harness without model should clear model and program: %+v, err = %v", switchedNoModel, err)
	}

	switchedWithModel, err := base.WithOptions(AgentOptions{Harness: "agy", Model: "gemini-4-neon-high"})
	if err != nil || switchedWithModel.Harness != "agy" || switchedWithModel.Model != "gemini-4-neon-high" || switchedWithModel.Program != "" {
		t.Fatalf("switched harness with model: %+v, err = %v", switchedWithModel, err)
	}

	if _, err := base.WithOptions(AgentOptions{Harness: "bogus"}); err == nil || !strings.Contains(err.Error(), `not "bogus"`) {
		t.Fatalf("invalid harness error = %v", err)
	}

	for _, name := range []string{"acp", "acp:opencode"} {
		if _, err := base.WithOptions(AgentOptions{Harness: name}); err == nil || !strings.Contains(err.Error(), "an override cannot switch to "+name) {
			t.Errorf("override to %s: err = %v", name, err)
		}
		if err := ValidateAgentOptions(AgentOptions{Harness: name}); err == nil {
			t.Errorf("ValidateAgentOptions(%q) passed", name)
		}
	}
	acp := Agent{Name: "review", AgentOptions: AgentOptions{Harness: "acp:opencode", Model: "anthropic/claude-sonnet-4-5"}, Program: "opencode", Args: []string{"acp"}, Prompt: "Review."}
	switched, err := acp.WithOptions(AgentOptions{Harness: "codex"})
	if want := (Agent{Name: "review", AgentOptions: AgentOptions{Harness: "codex"}, Prompt: "Review."}); err != nil || !reflect.DeepEqual(switched, want) {
		t.Fatalf("acp agent switched to codex: %+v, err = %v", switched, err)
	}

	neon := AgentOptions{Harness: "agy", Model: "gemini-4-neon-high"}
	opus := AgentOptions{Harness: "claude", Model: "opus", Effort: "high", Advisor: "fable"}
	for _, test := range []struct{ base, over, want AgentOptions }{
		{AgentOptions{}, neon, neon},
		{neon, AgentOptions{}, neon},
		{neon, AgentOptions{Model: "gemini-4-flash"}, AgentOptions{Harness: "agy", Model: "gemini-4-flash"}},
		{neon, AgentOptions{Harness: "agy"}, neon},
		{neon, AgentOptions{Harness: "claude"}, AgentOptions{Harness: "claude"}},
		{neon, opus, opus},
		{AgentOptions{Model: "opus"}, AgentOptions{Harness: "agy"}, AgentOptions{Harness: "agy"}},
		{opus, AgentOptions{Effort: "low"}, AgentOptions{Harness: "claude", Model: "opus", Effort: "low", Advisor: "fable"}},
		{opus, AgentOptions{Harness: "claude", Advisor: "opus"}, AgentOptions{Harness: "claude", Model: "opus", Effort: "high", Advisor: "opus"}},
		{opus, AgentOptions{Harness: "codex", Effort: "ultra"}, AgentOptions{Harness: "codex", Effort: "ultra"}},
	} {
		if got := MergeAgentOptions(test.base, test.over); got != test.want {
			t.Errorf("MergeAgentOptions(%+v, %+v) = %+v, want %+v", test.base, test.over, got, test.want)
		}
	}
}
