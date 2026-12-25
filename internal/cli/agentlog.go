package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/runner"
	"github.com/LeonBerner/jidoka/internal/step/contract"
	"github.com/spf13/cobra"
)

func newAgentLogCommand(options *commandOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "agent-log -- <command> [args...]",
		Short: "Run an agent and print its progress as readable lines",
		Long: "Run an agent and print its progress as it works. Claude Code's stream-json output becomes one line per message or action. Other output passes through. " +
			"Inside a step, the command writes the tokens and cost that the agent reports to the control directory, for the runner to record. " +
			"The agent gets the step's token that only reads in place of its forge token, as with jidoka agent. The command exits with the agent's exit code.",
		Args:               cobra.MinimumNArgs(1),
		DisableFlagParsing: false,
		RunE: func(command *cobra.Command, args []string) error {
			if err := useAgentToken(); err != nil {
				return err
			}
			usagePath := ""
			if directory := os.Getenv(contract.DirectoryEnv); directory != "" {
				usagePath = filepath.Join(directory, contract.UsageFile)
			}
			code, err := harness.Run(command.Context(), harness.Format, args, options.stdin, options.stdout, options.stderr, usagePath)
			if err != nil {
				return err
			}
			if code != 0 {
				return &runner.OutcomeError{State: runner.State(fmt.Sprintf("agent exited with status %d", code)), ExitCode: code}
			}
			return nil
		},
	}
}
