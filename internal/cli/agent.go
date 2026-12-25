package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forgeauth"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/runner"
	"github.com/LeonBerner/jidoka/internal/step/contract"
	"github.com/spf13/cobra"
)

func newAgentCommand(options *commandOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "agent <name>",
		Short: "Run one of the factory's agents inside a step",
		Long: "Run the agent in $JIDOKA_DIR/agents/<name>.md on the job's prompt.\n\n" +
			"The agent's system prompt holds these parts, in this order:\n" +
			"  - where the agent works\n" +
			"  - when the project has a home repository: where its clone is, to read its AGENTS.md first, and the paths of its docs\n" +
			"  - in a home repository: the projects the agent may read, with the path of each that jidoka checkout --read cloned\n" +
			"  - prompts/rules.md, if there is one\n" +
			"  - each skill in skills/ and in the home repository, with its description and the path of its SKILL.md\n" +
			"  - the agent file's prompt\n" +
			"The factory's skill wins over the home's skill of the same name. The command leaves out a broken skill in the home, with a warning.\n\n" +
			"JIDOKA_HARNESS, JIDOKA_MODEL, JIDOKA_EFFORT and JIDOKA_ADVISOR, when set, override the harness, model, effort and advisor from the agent file. " +
			"A Claude Code agent runs through claude-agent-acp, its Agent Client Protocol adapter, when that is on PATH and the agent file sets no command.\n\n" +
			"Progress prints as readable lines. The command records the tokens and cost that the agent reports. " +
			"When the harness reports no cost, JIDOKA_PRICES prices the tokens. " +
			"The command also records an estimate of the agent's context, at four bytes a token. " +
			"The estimate counts the system prompt, skills/core/SKILL.md, and the CLAUDE.md and AGENTS.md of the workspace and the home repository.\n\n" +
			"If the step goes past JIDOKA_BUDGET, the command stops the agent when its harness reports what it spent. " +
			"An agent does not start when a budget only in dollars could not hold it, because its harness reports no cost and JIDOKA_PRICES has no price for its model.\n\n" +
			"The command exits with the agent's exit code. " +
			"It exits with 75 when the harness's usage limit stopped the agent, so the job waits for the limit to reset and resumes at this step.\n\n" +
			"When the step has " + forgeauth.AgentTokenEnv + ", the agent gets that token, which only reads, in place of the step's forge token. " +
			"So the forge refuses a push or a comment, no matter how the agent makes one.",
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			control := os.Getenv(contract.DirectoryEnv)
			if control == "" {
				return errors.New("jidoka agent runs inside a step, where JIDOKA_DIR is set")
			}
			system, task, agent, err := agentTurn(control, args[0], options.stderr)
			if err != nil {
				return err
			}
			if err := useAgentToken(); err != nil {
				return err
			}
			context := append([]string{filepath.Join(control, "skills", "core", "SKILL.md"), "CLAUDE.md", "AGENTS.md"}, homeInstructions()...)
			code, err := agent.Run(command.Context(), system, task, contextTokens(system, context), options.stdout, options.stderr, filepath.Join(control, contract.UsageFile), exec.LookPath)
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

// The agent that this process starts gets the token that only reads. A script that starts an agent
// keeps the token that writes, for jidoka push and jidoka pr open.
func useAgentToken() error {
	swapped := forgeauth.ForAgent(os.Environ())
	names := append(slices.Clone(forgeauth.TokenVariables), forgeauth.AgentTokenEnv)
	for _, name := range names {
		if err := os.Unsetenv(name); err != nil {
			return err
		}
	}
	for _, entry := range swapped {
		if name, value, _ := strings.Cut(entry, "="); slices.Contains(names, name) {
			if err := os.Setenv(name, value); err != nil {
				return err
			}
		}
	}
	return nil
}

func agentTurn(control, name string, warn io.Writer) (system, task string, agent harness.Agent, err error) {
	body, err := os.ReadFile(filepath.Join(control, "agents", name+".md"))
	if err != nil {
		return "", "", harness.Agent{}, fmt.Errorf("agent %s is not in the factory's agents/: %w", name, err)
	}
	settings, err := contract.ParseAgent(name, string(body))
	if err != nil {
		return "", "", harness.Agent{}, fmt.Errorf("agents/%s.md: %w", name, err)
	}
	settings, err = settings.Override(contract.TrimOverride(contract.Override{
		Harness: os.Getenv(contract.HarnessEnv), Model: os.Getenv(contract.ModelEnv),
		Effort: os.Getenv(contract.EffortEnv), Advisor: os.Getenv(contract.AdvisorEnv),
	}))
	if err != nil {
		return "", "", harness.Agent{}, fmt.Errorf("agents/%s.md with JIDOKA_HARNESS, JIDOKA_MODEL, JIDOKA_EFFORT and JIDOKA_ADVISOR applied: %w", name, err)
	}
	agent.Agent = settings
	if agent.Prices, err = contract.ParsePrices(os.Getenv(contract.PricesEnv)); err != nil {
		return "", "", harness.Agent{}, err
	}
	if agent.Budget, err = contract.ParseBudget(os.Getenv(contract.BudgetEnv)); err != nil {
		return "", "", harness.Agent{}, err
	}
	header := fmt.Sprintf("You are working in a clone of %s on branch %s.",
		os.Getenv(contract.RepoEnv), os.Getenv(contract.BranchEnv))
	if baseBranch := os.Getenv(contract.BaseBranchEnv); baseBranch != "" {
		baseRef := os.Getenv(contract.BaseRefEnv)
		if baseRef == "" {
			baseRef = runnerv1.BaseRef(baseBranch)
		}
		header += fmt.Sprintf("\nThe target base branch is %s (base ref: %s).", baseBranch, baseRef)
	}
	header += fmt.Sprintf("\nThe control directory is %s. Files named below without a path are there.", control)
	parts := []string{header}
	if home := homePrompt(); home != "" {
		parts = append(parts, home)
	}
	if projects := readReposPrompt(control); projects != "" {
		parts = append(parts, projects)
	}
	if siblings := siblingsPrompt(); siblings != "" {
		parts = append(parts, siblings)
	}
	if rules, err := os.ReadFile(filepath.Join(control, "prompts", "rules.md")); err == nil && strings.TrimSpace(string(rules)) != "" {
		parts = append(parts, strings.TrimSpace(string(rules)))
	}
	index, err := skillsIndex(control, warn)
	if err != nil {
		return "", "", harness.Agent{}, err
	}
	if index != "" {
		parts = append(parts, index)
	}
	parts = append(parts, agent.Prompt)
	prompt, err := os.ReadFile(filepath.Join(control, contract.PromptFile))
	if err != nil {
		return "", "", harness.Agent{}, fmt.Errorf("read the job's prompt: %w", err)
	}
	return strings.Join(parts, "\n\n"), string(prompt), agent, nil
}

// contextTokens estimates at four bytes a token.
func contextTokens(system string, files []string) int64 {
	size := int64(len(system))
	var counted []os.FileInfo
	for _, path := range files {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || slices.ContainsFunc(counted, func(seen os.FileInfo) bool { return os.SameFile(seen, info) }) {
			continue
		}
		counted = append(counted, info)
		size += info.Size()
	}
	return size / 4
}

// Codex, Pi and agy load no skills of their own, so every harness gets this list.
func skillsIndex(control string, warn io.Writer) (string, error) {
	paths, err := filepath.Glob(filepath.Join(control, "skills", "*", "SKILL.md"))
	if err != nil {
		return "", err
	}
	var skills []listedSkill
	var names []string
	for _, path := range paths {
		body, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		skill, err := factory.ParseSkill(string(body))
		if err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
		skills = append(skills, listedSkill{Skill: skill, Path: path})
		names = append(names, filepath.Base(filepath.Dir(path)))
	}
	skills = append(skills, homeSkills(names, warn)...)
	if len(skills) == 0 {
		return "", nil
	}
	slices.SortStableFunc(skills, func(a, b listedSkill) int { return strings.Compare(a.Name, b.Name) })
	lines := []string{"Skills you can read. Open a SKILL.md when its description fits the task:"}
	for _, skill := range skills {
		lines = append(lines, fmt.Sprintf("- %s: %s (%s)", skill.Name, skill.Description, skill.Path))
	}
	return strings.Join(lines, "\n"), nil
}
