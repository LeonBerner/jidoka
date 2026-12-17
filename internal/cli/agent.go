package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/runner"
	"github.com/spf13/cobra"
)

// A pipeline step with agent: <name> runs jidoka agent.
func newAgentCommand(options *commandOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "agent <name>",
		Short: "Run one of the factory's agents inside a step",
		Long: "Run the agent in $JIDOKA_DIR/agents/<name>.md on the job's prompt. Its system prompt is where it is working, " +
			"then, in a home repository, the projects it may read, with the path of each that jidoka checkout --read cloned, " +
			"then prompts/rules.md if there is one, then each skill in skills/ with its description and the path of its SKILL.md, " +
			"then the agent file's prompt. JIDOKA_HARNESS, JIDOKA_MODEL, JIDOKA_EFFORT and JIDOKA_ADVISOR, when set, " +
			"override the harness, model, effort and advisor from the agent file. A Claude Code agent runs through claude-agent-acp, " +
			"its Agent Client Protocol adapter, when that is on PATH and the agent file sets no command. Progress prints as readable lines, " +
			"and the tokens and cost the agent reports are recorded, with an estimate at four bytes a token of its context: " +
			"the system prompt, skills/core/SKILL.md, and the workspace's CLAUDE.md and AGENTS.md. It exits with the agent's exit code.",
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
			code, err := agent.Run(command.Context(), system, task, contextTokens(system, control, "."), options.stdout, options.stderr, filepath.Join(control, harness.UsageFile), exec.LookPath)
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

func agentTurn(control, name string) (system, task string, agent harness.Agent, err error) {
	body, err := os.ReadFile(filepath.Join(control, "agents", name+".md"))
	if err != nil {
		return "", "", harness.Agent{}, fmt.Errorf("agent %s is not in the factory's agents/: %w", name, err)
	}
	agent, err = harness.ParseAgent(name, string(body))
	if err != nil {
		return "", "", harness.Agent{}, fmt.Errorf("agents/%s.md: %w", name, err)
	}
	agent, err = agent.Override(harness.TrimOverride(harness.Override{
		Harness: os.Getenv("JIDOKA_HARNESS"), Model: os.Getenv("JIDOKA_MODEL"),
		Effort: os.Getenv("JIDOKA_EFFORT"), Advisor: os.Getenv("JIDOKA_ADVISOR"),
	}))
	if err != nil {
		return "", "", harness.Agent{}, fmt.Errorf("agents/%s.md with JIDOKA_HARNESS, JIDOKA_MODEL, JIDOKA_EFFORT and JIDOKA_ADVISOR applied: %w", name, err)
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
	if projects := readReposPrompt(control); projects != "" {
		parts = append(parts, projects)
	}
	if rules, err := os.ReadFile(filepath.Join(control, "prompts", "rules.md")); err == nil && strings.TrimSpace(string(rules)) != "" {
		parts = append(parts, strings.TrimSpace(string(rules)))
	}
	index, err := skillsIndex(control)
	if err != nil {
		return "", "", harness.Agent{}, err
	}
	if index != "" {
		parts = append(parts, index)
	}
	parts = append(parts, agent.Prompt)
	prompt, err := os.ReadFile(filepath.Join(control, "prompt.md"))
	if err != nil {
		return "", "", harness.Agent{}, fmt.Errorf("read the job's prompt: %w", err)
	}
	return strings.Join(parts, "\n\n"), string(prompt), agent, nil
}

// contextTokens estimates, at four bytes a token, what Jidoka puts into an
// agent's context before its task: system, its instructions, then the router
// skill in the control directory and the CLAUDE.md and AGENTS.md at the root
// of the workspace, which the agent reads because its rules say so. A file
// that is missing adds nothing, and one linked to another counts once.
func contextTokens(system, control, workspace string) int64 {
	size := int64(len(system))
	var counted []os.FileInfo
	for _, path := range []string{filepath.Join(control, "skills", "core", "SKILL.md"), filepath.Join(workspace, "CLAUDE.md"), filepath.Join(workspace, "AGENTS.md")} {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || slices.ContainsFunc(counted, func(seen os.FileInfo) bool { return os.SameFile(seen, info) }) {
			continue
		}
		counted = append(counted, info)
		size += info.Size()
	}
	return size / 4
}

// skillsIndex lists the skills in the control directory by name, each with its
// description and the full path of its SKILL.md. Codex, Pi and agy load no
// skills of their own, so every harness gets this list and opens the files
// itself. It is empty when there are no skills.
func skillsIndex(control string) (string, error) {
	paths, err := filepath.Glob(filepath.Join(control, "skills", "*", "SKILL.md"))
	if err != nil || len(paths) == 0 {
		return "", err
	}
	// A skill is named after its folder.
	slices.SortFunc(paths, func(a, b string) int {
		return strings.Compare(filepath.Base(filepath.Dir(a)), filepath.Base(filepath.Dir(b)))
	})
	lines := []string{"Skills you can read. Open a SKILL.md when its description fits the task:"}
	for _, path := range paths {
		body, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		skill, err := factory.ParseSkill(string(body))
		if err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
		lines = append(lines, fmt.Sprintf("- %s: %s (%s)", skill.Name, skill.Description, path))
	}
	return strings.Join(lines, "\n"), nil
}
