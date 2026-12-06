package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/runner"
	"github.com/spf13/cobra"
)

// newAgentCommand runs one of the factory's agents inside a step. A pipeline
// step with agent: <name> runs it.
func newAgentCommand(options *commandOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "agent <name>",
		Short: "Run one of the factory's agents inside a step",
		Long: "Run the agent in $JIDOKA_DIR/agents/<name>.md on the job's prompt. Its system prompt is where it is working, " +
			"then prompts/rules.md if there is one, then the agent file's prompt. JIDOKA_HARNESS and JIDOKA_MODEL, when set, " +
			"override the harness and model from the agent file. Progress prints as readable lines, " +
			"and the tokens and cost the agent reports are recorded. It exits with the agent's exit code.",
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			control := os.Getenv("JIDOKA_DIR")
			if control == "" {
				return errors.New("jidoka agent runs inside a step, where JIDOKA_DIR is set")
			}
			system, task, agent, err := agentTurn(control, args[0])
			if err != nil {
				return err
			}
			argv, stdin := agent.Command(system, task)
			usagePath := filepath.Join(control, harness.UsageFile)
			harness.RecordAgent(usagePath, runnerv1.Agent{Name: agent.Name, Harness: agent.Harness, Model: agent.Model})
			code, err := harness.Run(command.Context(), agent.Format(), argv, strings.NewReader(stdin), options.stdout, options.stderr, usagePath)
			if err != nil {
				return fmt.Errorf("agent %s: %w", agent.Name, err)
			}
			if code != 0 {
				return &runner.OutcomeError{State: runner.State(fmt.Sprintf("agent %s exited with status %d", agent.Name, code)), ExitCode: code}
			}
			return nil
		},
	}
}

// agentTurn reads the agent file and builds its system prompt and task.
func agentTurn(control, name string) (system, task string, agent harness.Agent, err error) {
	body, err := os.ReadFile(filepath.Join(control, "agents", name+".md"))
	if err != nil {
		return "", "", harness.Agent{}, fmt.Errorf("agent %s is not in the factory's agents/: %w", name, err)
	}
	agent, err = harness.ParseAgent(name, string(body))
	if err != nil {
		return "", "", harness.Agent{}, fmt.Errorf("agents/%s.md: %w", name, err)
	}
	agent, err = agent.Override(strings.TrimSpace(os.Getenv("JIDOKA_HARNESS")), strings.TrimSpace(os.Getenv("JIDOKA_MODEL")))
	if err != nil {
		return "", "", harness.Agent{}, fmt.Errorf("JIDOKA_HARNESS: %w", err)
	}
	header := fmt.Sprintf("You are working in a clone of %s on branch %s.",
		os.Getenv("JIDOKA_REPO"), os.Getenv("JIDOKA_BRANCH"))
	if baseBranch := os.Getenv("JIDOKA_BASE_BRANCH"); baseBranch != "" {
		baseRef := os.Getenv("JIDOKA_BASE_REF")
		if baseRef == "" {
			baseRef = runnerv1.BaseRef(baseBranch)
		}
		header += fmt.Sprintf("\nThe target base branch is %s (base ref: %s).", baseBranch, baseRef)
	}
	header += fmt.Sprintf("\nThe control directory is %s. Files named below without a path are there.", control)
	parts := []string{header}
	if rules, err := os.ReadFile(filepath.Join(control, "prompts", "rules.md")); err == nil && strings.TrimSpace(string(rules)) != "" {
		parts = append(parts, strings.TrimSpace(string(rules)))
	}
	parts = append(parts, agent.Prompt)
	prompt, err := os.ReadFile(filepath.Join(control, "prompt.md"))
	if err != nil {
		return "", "", harness.Agent{}, fmt.Errorf("read the job's prompt: %w", err)
	}
	return strings.Join(parts, "\n\n"), string(prompt), agent, nil
}
