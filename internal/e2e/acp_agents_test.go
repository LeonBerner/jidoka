package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/harness"
)

// acpAgentsEnv lists the commands of real agents that speak the Agent Client
// Protocol, separated by commas, such as "opencode acp,gemini
// --experimental-acp". TestACPAgents runs each.
const acpAgentsEnv = "JIDOKA_ACP_AGENTS"

// acpAgentTask is the small task each agent is given.
const acpAgentTask = "Create a file named hello.txt in the current directory that holds the one word hello. Change nothing else, then stop."

// TestACPAgents runs each real agent JIDOKA_ACP_AGENTS lists through jidoka
// agent, as a step does, on a small task in a throwaway repository. It fails
// when something every agent must do does not hold: it starts, ends its turn,
// edits a file and writes a log the transcript can read. It prints a line for
// each thing an agent may leave out: a choice of model, tokens and cost. It is
// the check a team runs before a factory trusts a new agent. Each agent must
// be signed in, or have its key in the environment.
func TestACPAgents(t *testing.T) {
	var commands []string
	for command := range strings.SplitSeq(os.Getenv(acpAgentsEnv), ",") {
		if command = strings.TrimSpace(command); command != "" {
			commands = append(commands, command)
		}
	}
	if len(commands) == 0 {
		t.Skipf("set %s to the commands of agents that speak ACP, such as 'opencode acp', to run them", acpAgentsEnv)
	}
	for _, command := range commands {
		t.Run(command, func(t *testing.T) { checkACPAgent(t, command) })
	}
}

// startedLine is an acp agent's first line, with the model when it offers a
// choice of one.
var startedLine = regexp.MustCompile(`^\S+ \(ACP\) started(?: with (\S+))?$`)

func checkACPAgent(t *testing.T, command string) {
	repository, control := t.TempDir(), t.TempDir()
	if output, err := exec.Command("git", "-C", repository, "init", "--quiet").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, output)
	}
	agent := "---\nharness: acp\ncommand: " + command + "\n---\nYou are being checked by Jidoka, which runs you headless. Do exactly what the task says.\n"
	for path, body := range map[string]string{"agents/check.md": agent, "prompt.md": acpAgentTask} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(control, path)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(control, path), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()
	run := exec.CommandContext(ctx, filepath.Join(jidokaBin, "jidoka"), "agent", "check")
	run.Dir = repository
	run.Env = append(os.Environ(), "JIDOKA_DIR="+control, "JIDOKA_REPO=owner/check", "JIDOKA_BRANCH=jidoka/1", "JIDOKA_HARNESS=", "JIDOKA_MODEL=")
	var stdout, stderr bytes.Buffer
	run.Stdout, run.Stderr = &stdout, &stderr
	runErr := run.Run()
	log := strings.Split(strings.TrimRight(stdout.String(), "\n"), "\n")
	var usage harness.Usage
	if data, err := os.ReadFile(filepath.Join(control, harness.UsageFile)); err == nil {
		_ = json.Unmarshal(data, &usage)
	}

	report := func(must bool, what string, ok bool, detail string) {
		kind, verdict := "may lack ", "reported"
		if must {
			kind, verdict = "must hold", "ok"
		}
		if !ok {
			verdict = "missing"
			if must {
				verdict = "FAILED"
				t.Fail()
			}
		}
		t.Logf("%s  %-13s %-8s %s", kind, what, verdict, detail)
	}
	started := startedLine.FindStringSubmatch(log[0])
	report(true, "starts", started != nil, log[0])
	last := log[len(log)-1]
	report(true, "ends its turn", runErr == nil && strings.HasPrefix(last, "Finished in "), fmt.Sprintf("%s (exit: %v)", last, runErr))
	hello, _ := os.ReadFile(filepath.Join(repository, "hello.txt"))
	report(true, "edits a file", strings.Contains(strings.ToLower(string(hello)), "hello"), fmt.Sprintf("hello.txt holds %q", firstLineOf(string(hello))))
	raw := 0
	for _, line := range log {
		if strings.HasPrefix(strings.TrimSpace(line), "{") {
			raw++
		}
	}
	report(true, "readable log", raw == 0 && len(log) >= 2, fmt.Sprintf("%d lines, %d of them raw JSON", len(log), raw))

	model := ""
	if started != nil {
		model = started[1]
	}
	report(false, "model choice", model != "", "the session's model: "+orNone(model))
	var agentModel string
	var input, output *int64
	if len(usage.Agents) > 0 {
		agent := usage.Agents[len(usage.Agents)-1]
		agentModel, input, output = agent.Model, agent.InputTokens, agent.OutputTokens
	}
	report(false, "model", agentModel != "", "recorded: "+orNone(agentModel))
	report(false, "tokens", usage.Tokens > 0, fmt.Sprintf("%d in all, %s in and %s out", usage.Tokens, tokenCount(input), tokenCount(output)))
	report(false, "cost", !usage.CostUnknown, fmt.Sprintf("$%.4f", usage.Cost))
	t.Logf("its log:\n%s", stdout.String())
	if t.Failed() {
		t.Logf("its stderr:\n%s", stderr.String())
	}
}

func firstLineOf(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return line
}

func orNone(text string) string {
	if text == "" {
		return "none"
	}
	return text
}

func tokenCount(tokens *int64) string {
	if tokens == nil {
		return "none"
	}
	return fmt.Sprint(*tokens)
}
