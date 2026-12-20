package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forgeauth"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/runner"
)

func TestAgentBuildsItsTurnFromTheControlDirectory(t *testing.T) {
	control := t.TempDir()
	writeControl := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(control, path)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(control, path), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeControl("agents/review.md", "---\nharness: codex\n---\nReview the branch.\n")
	writeControl("prompts/rules.md", "Run headless.\n")
	writeControl("prompt.md", "Fix the toast.")
	t.Setenv("JIDOKA_REPO", "owner/repo")
	t.Setenv("JIDOKA_BRANCH", "jidoka/7")
	t.Setenv("JIDOKA_HARNESS", "")
	t.Setenv("JIDOKA_MODEL", "")
	t.Setenv("JIDOKA_EFFORT", "")
	t.Setenv("JIDOKA_ADVISOR", "")

	system, task, agent, err := agentTurn(control, "review", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if agent.Harness != "codex" || task != "Fix the toast." {
		t.Fatalf("agent = %+v, task = %q", agent, task)
	}
	want := "You are working in a clone of owner/repo on branch jidoka/7.\nThe control directory is " + control + ". Files named below without a path are there.\n\nRun headless.\n\nReview the branch."
	if system != want {
		t.Fatalf("system =\n%s\nwant\n%s", system, want)
	}
	if _, _, _, err := agentTurn(control, "missing", io.Discard); err == nil || !strings.Contains(err.Error(), "agent missing is not in the factory's agents/") {
		t.Fatalf("missing agent error = %v", err)
	}
}

func TestAgentListsTheSkillsAfterTheRulesInEveryHarness(t *testing.T) {
	control := t.TempDir()
	for path, body := range map[string]string{
		"agents/review.md":             "---\nharness: codex\n---\nReview the branch.\n",
		"prompts/rules.md":             "Run headless.\n",
		"prompt.md":                    "Fix the toast.",
		"skills/review/SKILL.md":       "---\nname: review\ndescription: Review a change.\n---\n",
		"skills/core/SKILL.md":         "---\nname: core\ndescription: >-\n  Read first,\n  then the rest.\n---\nPick a playbook.\n",
		"skills/core/playbooks/fix.md": "# Fix\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(control, path)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(control, path), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("JIDOKA_REPO", "owner/repo")
	t.Setenv("JIDOKA_BRANCH", "jidoka/7")
	t.Setenv("JIDOKA_MODEL", "")
	t.Setenv("JIDOKA_EFFORT", "")
	t.Setenv("JIDOKA_ADVISOR", "")

	want := "You are working in a clone of owner/repo on branch jidoka/7.\nThe control directory is " + control + ". Files named below without a path are there.\n\n" +
		"Run headless.\n\n" +
		"Skills you can read. Open a SKILL.md when its description fits the task:\n" +
		"- core: Read first, then the rest. (" + filepath.Join(control, "skills", "core", "SKILL.md") + ")\n" +
		"- review: Review a change. (" + filepath.Join(control, "skills", "review", "SKILL.md") + ")\n\n" +
		"Review the branch."
	for _, name := range harness.Names() {
		t.Setenv("JIDOKA_HARNESS", name)
		system, _, agent, err := agentTurn(control, "review", io.Discard)
		if err != nil || agent.Harness != name {
			t.Fatalf("%s: agent = %+v, err = %v", name, agent, err)
		}
		if system != want {
			t.Errorf("%s: system =\n%s\nwant\n%s", name, system, want)
		}
	}
}

// An agent's context is its instructions, the router skill and the
// repository's CLAUDE.md and AGENTS.md. jidoka agent records an estimate of it,
// four bytes a token, with the agent, and a CLAUDE.md linked to AGENTS.md counts
// once.
func TestAgentRecordsAnEstimateOfItsContext(t *testing.T) {
	control, workspace, bin := t.TempDir(), t.TempDir(), t.TempDir()
	router := "---\nname: core\ndescription: Read first.\n---\n" + strings.Repeat("Pick a playbook.\n", 50)
	for path, body := range map[string]string{
		filepath.Join(control, "agents", "implement.md"):     "---\nharness: claude\n---\nChange the code.\n",
		filepath.Join(control, "prompts", "rules.md"):        "Run headless.\n",
		filepath.Join(control, "prompt.md"):                  "Fix the toast.",
		filepath.Join(control, "skills", "core", "SKILL.md"): router,
		filepath.Join(workspace, "AGENTS.md"):                strings.Repeat("Run just check.\n", 100),
		filepath.Join(bin, "claude"):                         "#!/bin/sh\nprintf '%s\\n' '{\"type\":\"result\",\"usage\":{\"input_tokens\":5}}'\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("AGENTS.md", filepath.Join(workspace, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(workspace)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+pathWithoutACP())
	t.Setenv("JIDOKA_DIR", control)
	t.Setenv("JIDOKA_REPO", "owner/repo")
	t.Setenv("JIDOKA_BRANCH", "jidoka/7")
	t.Setenv("JIDOKA_BASE_BRANCH", "")
	t.Setenv("JIDOKA_HARNESS", "")
	t.Setenv("JIDOKA_MODEL", "")
	t.Setenv("JIDOKA_EFFORT", "")
	t.Setenv("JIDOKA_ADVISOR", "")

	var stdout, stderr bytes.Buffer
	if code := Execute(t.Context(), []string{"agent", "implement"}, strings.NewReader(""), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, stderr.String())
	}
	system := "You are working in a clone of owner/repo on branch jidoka/7.\nThe control directory is " + control + ". Files named below without a path are there.\n\n" +
		"Run headless.\n\n" +
		"Skills you can read. Open a SKILL.md when its description fits the task:\n" +
		"- core: Read first. (" + filepath.Join(control, "skills", "core", "SKILL.md") + ")\n\n" +
		"Change the code."
	want := int64(len(system)+len(router)+1600) / 4
	data, err := os.ReadFile(filepath.Join(control, harness.UsageFile))
	if err != nil {
		t.Fatal(err)
	}
	var usage harness.Usage
	if err := json.Unmarshal(data, &usage); err != nil || len(usage.Agents) != 1 || usage.Agents[0].ContextTokens != want {
		t.Fatalf("agents = %+v, err = %v, want context tokens %d", usage.Agents, err, want)
	}
}

// A script holds the token that writes, for jidoka push and jidoka pr open. The
// agent that it starts with jidoka agent gets the one that only reads. Without
// one, the agent keeps the step's token.
func TestAnAgentAScriptStartsGetsTheTokenThatOnlyReads(t *testing.T) {
	for _, test := range []struct {
		name  string
		agent string
		want  string
	}{
		{"with a token that only reads", "read-token", "JIDOKA_FORGE_TOKEN=read-token GH_TOKEN=read-token GITHUB_TOKEN=read-token JIDOKA_FORGE_AGENT_TOKEN=unset"},
		{"without one", "", "JIDOKA_FORGE_TOKEN=write-token GH_TOKEN=write-token GITHUB_TOKEN=write-token JIDOKA_FORGE_AGENT_TOKEN=unset"},
	} {
		t.Run(test.name, func(t *testing.T) {
			control, bin := t.TempDir(), t.TempDir()
			seen := filepath.Join(t.TempDir(), "tokens")
			for path, body := range map[string]string{
				filepath.Join(control, "agents", "publish.md"): "---\nharness: claude\n---\nWrite the pull request.\n",
				filepath.Join(control, "prompt.md"):            "Fix the toast.",
				filepath.Join(bin, "claude"): "#!/bin/sh\necho \"JIDOKA_FORGE_TOKEN=$JIDOKA_FORGE_TOKEN GH_TOKEN=$GH_TOKEN GITHUB_TOKEN=$GITHUB_TOKEN JIDOKA_FORGE_AGENT_TOKEN=${JIDOKA_FORGE_AGENT_TOKEN-unset}\" > " + seen + "\n" +
					"printf '%s\\n' '{\"type\":\"result\",\"usage\":{\"input_tokens\":5}}'\n",
			} {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			t.Chdir(t.TempDir())
			t.Setenv("PATH", bin+string(os.PathListSeparator)+pathWithoutACP())
			t.Setenv("JIDOKA_DIR", control)
			for _, name := range []string{"JIDOKA_HARNESS", "JIDOKA_MODEL", "JIDOKA_EFFORT", "JIDOKA_ADVISOR"} {
				t.Setenv(name, "")
			}
			for _, name := range forgeauth.TokenVariables {
				t.Setenv(name, "write-token")
			}
			t.Setenv(forgeauth.AgentTokenEnv, test.agent)
			if test.agent == "" {
				if err := os.Unsetenv(forgeauth.AgentTokenEnv); err != nil {
					t.Fatal(err)
				}
			}
			var stdout, stderr bytes.Buffer
			if code := Execute(t.Context(), []string{"agent", "publish"}, strings.NewReader(""), &stdout, &stderr, "test"); code != 0 {
				t.Fatalf("code = %d, stderr = %s", code, stderr.String())
			}
			got, err := os.ReadFile(seen)
			if err != nil || strings.TrimSpace(string(got)) != test.want {
				t.Fatalf("the agent had %q (%v), want %q", got, err, test.want)
			}
		})
	}
}

func TestAgentNeedsAStep(t *testing.T) {
	t.Setenv("JIDOKA_DIR", "")
	var stdout, stderr bytes.Buffer
	if code := Execute(t.Context(), []string{"agent", "implement"}, strings.NewReader(""), &stdout, &stderr, "test"); code == 0 || !strings.Contains(stderr.String(), "runs inside a step") {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
}

func TestAgentRespectsHarnessAndModelEnvOverrides(t *testing.T) {
	control := t.TempDir()
	for path, body := range map[string]string{
		"agents/review.md": "---\nharness: claude\nmodel: sonnet\ncommand: /opt/claude\n---\nReview the branch.\n",
		"prompt.md":        "Fix the toast.",
	} {
		full := filepath.Join(control, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("JIDOKA_EFFORT", "")
	t.Setenv("JIDOKA_ADVISOR", "")
	t.Setenv("JIDOKA_HARNESS", "agy")
	t.Setenv("JIDOKA_MODEL", "gemini-4-neon-high")
	_, _, agent, err := agentTurn(control, "review", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if agent.Harness != "agy" || agent.Model != "gemini-4-neon-high" || agent.Program != "" {
		t.Fatalf("agent = %+v", agent)
	}

	t.Setenv("JIDOKA_HARNESS", "codex")
	t.Setenv("JIDOKA_MODEL", "")
	_, _, agent, err = agentTurn(control, "review", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if agent.Harness != "codex" || agent.Model != "" || agent.Program != "" {
		t.Fatalf("agent = %+v", agent)
	}

	t.Setenv("JIDOKA_HARNESS", "")
	t.Setenv("JIDOKA_MODEL", "opus")
	_, _, agent, err = agentTurn(control, "review", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if agent.Harness != "claude" || agent.Model != "opus" || agent.Program != "/opt/claude" {
		t.Fatalf("agent = %+v", agent)
	}

	t.Setenv("JIDOKA_EFFORT", "high")
	t.Setenv("JIDOKA_ADVISOR", "fable")
	_, _, agent, err = agentTurn(control, "review", io.Discard)
	if err != nil || agent.Effort != "high" || agent.Advisor != "fable" {
		t.Fatalf("agent = %+v, err = %v", agent, err)
	}
	t.Setenv("JIDOKA_EFFORT", "ultra")
	if _, _, _, err := agentTurn(control, "review", io.Discard); err == nil || !strings.Contains(err.Error(), "effort on harness claude") {
		t.Fatalf("error = %v", err)
	}
	t.Setenv("JIDOKA_EFFORT", "")
	t.Setenv("JIDOKA_ADVISOR", "")

	t.Setenv("JIDOKA_HARNESS", "bogus")
	t.Setenv("JIDOKA_MODEL", "")
	if _, _, _, err := agentTurn(control, "review", io.Discard); err == nil || !strings.Contains(err.Error(), "JIDOKA_HARNESS") {
		t.Fatalf("error = %v", err)
	}
}

// TestJidokaAgentHelper lets TestRunnerShellScriptsRespectHarnessAndModelOverrides
// invoke the real jidoka CLI from inside shell scripts without building a
// separate binary.
func TestJidokaAgentHelper(t *testing.T) {
	if os.Getenv("JIDOKA_TEST_CLI") != "1" {
		return
	}
	sep := slices.Index(os.Args, "--")
	if sep < 0 {
		os.Exit(2)
	}
	os.Exit(Execute(t.Context(), os.Args[sep+1:], os.Stdin, os.Stdout, os.Stderr, "test"))
}

func TestRunnerShellScriptsRespectHarnessAndModelOverrides(t *testing.T) {
	binDir := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "invocations.log")
	testBinary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	writeBin := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(binDir, name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	writeBin("jidoka", fmt.Sprintf(`#!/bin/sh
if [ "$1" = "push" ]; then
  exit 0
fi
exec env JIDOKA_TEST_CLI=1 %q -test.run=^TestJidokaAgentHelper$ -- "$@"
`, testBinary))

	// Fake agy writes review.json when reviewing, as the review agent does.
	writeBin("agy", fmt.Sprintf(`#!/bin/sh
model=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "--model" ]; then
    model="$arg"
  fi
  prev="$arg"
done
printf 'agy %%s\n' "$model" >> %q
if [ ! -f "$JIDOKA_DIR/review.json" ]; then
  if [ -f "$JIDOKA_DIR/first-review.json" ]; then
    printf '{"verdict":"accepted","summary":"All fixed."}\n' > "$JIDOKA_DIR/review.json"
  else
    printf '{"verdict":"revision_needed","summary":"Fix one issue."}\n' > "$JIDOKA_DIR/review.json"
  fi
fi
printf '{"event":"init","init":{"model":"gemini-4-neon-high"}}\n'
printf '{"event":"result","result":{"status":"SUCCESS","num_turns":1,"usage":{"total_tokens":120}}}\n'
`, logFile))

	writeBin("claude", fmt.Sprintf(`#!/bin/sh
model=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "--model" ]; then
    model="$arg"
  fi
  prev="$arg"
done
printf 'claude %%s\n' "$model" >> %q
printf '{"type":"system","subtype":"init","model":"claude-opus-5-5"}\n'
printf '{"type":"result","num_turns":1,"total_cost_usd":0.42,"usage":{"input_tokens":50,"output_tokens":10}}\n'
`, logFile))

	request := runnerv1.RunRequest{
		RunID:      "run_0123456789abcdef01234567",
		JobID:      "j_1",
		Pipeline:   "neon",
		Repository: "owner/repo",
		Branch:     "jidoka/j_1",
		Vars:       map[string]string{"repo": "owner/repo"},
		Prompt:     "Add feature X.",
		Files: map[string]string{
			"agents/review.md":  "---\nharness: claude\n---\nReview the branch.\n",
			"agents/revise.md":  "---\nharness: claude\n---\nAddress the review.\n",
			"agents/publish.md": "---\nharness: claude\n---\nOpen a PR.\n",
			// Shell scripts matching examples/factory/scripts/{review,revise,publish}.sh.
			"scripts/review.sh":  "#!/bin/sh\nset -e\nrm -f \"$JIDOKA_DIR/review.json\"\njidoka agent review\njidoka verdict\n",
			"scripts/revise.sh":  "#!/bin/sh\nset -e\n[ \"$(jidoka verdict)\" = revision_needed ] || exit 0\njidoka agent revise\nmv \"$JIDOKA_DIR/review.json\" \"$JIDOKA_DIR/first-review.json\"\njidoka agent review\njidoka verdict\n",
			"scripts/publish.sh": "#!/bin/sh\nset -e\njidoka push\njidoka agent publish\n",
		},
		Steps: []runnerv1.Step{
			{Name: "review", Run: "review.sh", Harness: "agy", Model: "gemini-4-neon-high"},
			{Name: "revise", Run: "revise.sh", Harness: "agy", Model: "gemini-4-neon-high"},
			{Name: "publish", Run: "publish.sh", Harness: "claude", Model: "opus"},
		},
		TimeoutMillis: time.Minute.Milliseconds(),
		GitName:       "jidoka-bot",
		GitEmail:      "jidoka-bot@users.noreply.github.com",
	}

	root := t.TempDir()
	workspace, err := runner.PrepareWorkspace(runner.WorkspaceOptions{
		Request:     request,
		Root:        root,
		GitHubToken: "token",
		Environment: []string{"PATH=" + binDir + string(os.PathListSeparator) + pathWithoutACP()},
		Home:        filepath.Join(root, "home"),
		Jidoka:      filepath.Join(binDir, "jidoka"),
	})
	if err != nil {
		t.Fatal(err)
	}
	result := runner.RunSteps(t.Context(), request, workspace, t.TempDir())
	if result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v", result)
	}

	wantReview := []runnerv1.Agent{{Name: "review", Harness: "agy", Model: "gemini-4-neon-high"}}
	wantRevise := []runnerv1.Agent{
		{Name: "revise", Harness: "agy", Model: "gemini-4-neon-high"},
		{Name: "review", Harness: "agy", Model: "gemini-4-neon-high"},
	}
	wantPublish := []runnerv1.Agent{{Name: "publish", Harness: "claude", Model: "opus"}}
	if !reflect.DeepEqual(named(t, result.Stages[0].Agents), wantReview) {
		t.Fatalf("review stage agents = %+v, want %+v", result.Stages[0].Agents, wantReview)
	}
	if !reflect.DeepEqual(named(t, result.Stages[1].Agents), wantRevise) {
		t.Fatalf("revise stage agents = %+v, want %+v", result.Stages[1].Agents, wantRevise)
	}
	if !reflect.DeepEqual(named(t, result.Stages[2].Agents), wantPublish) {
		t.Fatalf("publish stage agents = %+v, want %+v", result.Stages[2].Agents, wantPublish)
	}
	if result.Stages[0].Tokens == nil || *result.Stages[0].Tokens != 120 || !result.Stages[0].CostUnknown {
		t.Fatalf("review usage = %+v", result.Stages[0])
	}
	if result.Stages[1].Tokens == nil || *result.Stages[1].Tokens != 240 {
		t.Fatalf("revise usage = %+v", result.Stages[1])
	}
	if result.Stages[2].Tokens == nil || *result.Stages[2].Tokens != 60 || result.Stages[2].Cost == nil || *result.Stages[2].Cost != 0.42 {
		t.Fatalf("publish usage = %+v", result.Stages[2])
	}

	invocations, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(invocations)), "\n")
	wantLines := []string{
		"agy gemini-4-neon-high",
		"agy gemini-4-neon-high",
		"agy gemini-4-neon-high",
		"claude opus",
	}
	if !slices.Equal(lines, wantLines) {
		t.Fatalf("invocations = %q, want %q", lines, wantLines)
	}

	control := t.TempDir()
	if err := os.MkdirAll(filepath.Join(control, "agents"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(control, "agents", "review.md"), []byte("---\nharness: claude\n---\nReview.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(control, "prompt.md"), []byte("Check it."), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+pathWithoutACP())
	t.Setenv("JIDOKA_DIR", control)
	t.Setenv("JIDOKA_HARNESS", "agy")
	t.Setenv("JIDOKA_MODEL", "gemini-4-neon-high")
	var stdout, stderr bytes.Buffer
	if code := Execute(t.Context(), []string{"agent", "review"}, strings.NewReader(""), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, stderr.String())
	}
	rawUsage, err := os.ReadFile(filepath.Join(control, harness.UsageFile))
	if err != nil {
		t.Fatal(err)
	}
	var usage harness.Usage
	if err := json.Unmarshal(rawUsage, &usage); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(named(t, usage.Agents), wantReview) || usage.Tokens != 120 {
		t.Fatalf("usage.json = %+v", usage)
	}
}

// named keeps who ran. It checks that each agent says when it started and ended,
// which the tests that call it do not compare.
func named(t *testing.T, agents []runnerv1.Agent) []runnerv1.Agent {
	t.Helper()
	names := make([]runnerv1.Agent, len(agents))
	for i, agent := range agents {
		if agent.StartedAt.IsZero() || agent.EndedAt.Before(agent.StartedAt) {
			t.Errorf("agent %s ran from %v to %v", agent.Name, agent.StartedAt, agent.EndedAt)
		}
		names[i] = runnerv1.Agent{Name: agent.Name, Harness: agent.Harness, Model: agent.Model}
	}
	return names
}

// pathWithoutACP is PATH without the directories that hold claude-agent-acp,
// so a step runs the fake claude on PATH, not Claude Code through its ACP
// adapter.
func pathWithoutACP() string {
	var kept []string
	for _, directory := range filepath.SplitList(os.Getenv("PATH")) {
		if _, err := os.Stat(filepath.Join(directory, "claude-agent-acp")); err != nil {
			kept = append(kept, directory)
		}
	}
	return strings.Join(kept, string(os.PathListSeparator))
}
