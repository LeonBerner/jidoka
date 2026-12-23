package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/LeonBerner/jidoka/internal/runner"
	"github.com/LeonBerner/jidoka/internal/updater"
	"github.com/spf13/cobra"
)

type commandOptions struct {
	configPath string
	stdin      io.Reader
	stdout     io.Writer
	stderr     io.Writer
	version    string
}

func Execute(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, version string) int {
	options := &commandOptions{stdin: stdin, stdout: stdout, stderr: stderr, version: version}
	root := newRootCommand(options)
	root.SetArgs(args)
	root.SetIn(stdin)
	root.SetOut(stdout)
	root.SetErr(stderr)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return 0
	}
	var outcome *runner.OutcomeError
	if errors.As(err, &outcome) {
		fmt.Fprintf(stderr, "jidoka: %s\n", outcome.Error())
		return outcome.ExitCode
	}
	var runtime *runner.RuntimeError
	if errors.As(err, &runtime) {
		fmt.Fprintf(stderr, "jidoka: %s\n", runtime.Error())
		return 1
	}
	fmt.Fprintf(stderr, "jidoka: %s\n", err)
	return 2
}

func newRootCommand(options *commandOptions) *cobra.Command {
	root := &cobra.Command{
		Use:           "jidoka",
		Short:         "Assign work to coding agents and track every run",
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	root.PersistentFlags().StringVar(&options.configPath, "config", "", "configuration file (default config.yaml or runner.yaml in the current directory)")
	root.AddCommand(newInitCommand(options))
	root.AddCommand(newFactoryCommand(options))
	root.AddCommand(newStartCommand(options))
	root.AddCommand(newReloadCommand(options))
	root.AddCommand(newEvalCommand(options))
	root.AddCommand(newBlameCommand(options))
	root.AddCommand(newRunnerCommand(options))
	root.AddCommand(newTokenCommand(options))
	root.AddCommand(newGitHubCommand(options))
	root.AddCommand(newInviteCommand(options))
	root.AddCommand(newUserCommand(options))
	root.AddCommand(newAdminCommand(options))
	root.AddCommand(newUpdateCommand(options))
	root.AddCommand(newKubernetesCommand(options))
	root.AddCommand(newInsideCommand(options))
	root.AddCommand(newAgentLogCommand(options))
	root.AddCommand(newAgentCommand(options))
	root.AddCommand(newCheckoutCommand(options))
	root.AddCommand(newPRCommand(options))
	root.AddCommand(newPushCommand(options))
	root.AddCommand(newMergeCommand(options))
	root.AddCommand(newVerdictCommand(options))
	root.AddCommand(newGateCommand(options))
	root.AddCommand(newCheckCommand(options))
	root.AddCommand(newVerifyCommand(options))
	root.AddCommand(newHoldoutCommand(options))
	root.AddCommand(newLessonsCommand(options))
	root.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print the Jidoka version",
		Args:  cobra.NoArgs,
		Run: func(_ *cobra.Command, _ []string) {
			fmt.Fprintln(options.stdout, options.version)
		},
	})
	return root
}

func newUpdateCommand(options *commandOptions) *cobra.Command {
	var requestedVersion string
	var allowDowngrade bool
	update := &cobra.Command{
		Use:   "update",
		Short: "Update Jidoka to the latest or a specific released version",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			result, err := updater.Update(command.Context(), updater.Options{
				Version:        requestedVersion,
				Current:        options.version,
				AllowDowngrade: allowDowngrade,
			})
			if err != nil {
				return err
			}
			if result.AlreadyCurrent {
				fmt.Fprintf(options.stdout, "jidoka %s is already installed\n", result.Version)
				return nil
			}
			fmt.Fprintf(options.stdout, "updated jidoka to %s\n", result.Version)
			return nil
		},
	}
	update.Flags().StringVar(&requestedVersion, "version", "", "release version to install, such as v0.5.0 (default latest)")
	update.Flags().BoolVar(&allowDowngrade, "allow-downgrade", false, "install a release older than the running one")
	return update
}
