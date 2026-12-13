package cli

import (
	"fmt"
	"io"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/runner"
	"github.com/spf13/cobra"
)

func newFactoryCommand(options *commandOptions) *cobra.Command {
	root := &cobra.Command{
		Use:   "factory",
		Short: "Inspect and upgrade factory files",
	}
	var force bool
	upgrade := &cobra.Command{
		Use:   "upgrade",
		Short: "Upgrade shipped factory files without overwriting your edits",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			jidokaConfig, err := config.LoadConfig(options.configPath)
			if err != nil {
				return err
			}
			return upgradeFactory(jidokaConfig.Server.Factory, force, options.stdout)
		},
	}
	upgrade.Flags().BoolVar(&force, "force", false, "overwrite edited files with the shipped versions")
	root.AddCommand(upgrade)
	var directory string
	check := &cobra.Command{
		Use:   "check",
		Short: "Check that the factory loads against config.yaml, with no server and no database",
		Long: "Check runs the checks jidoka start and jidoka reload run on the factory directory and config.yaml,\n" +
			"and prints every problem it finds. Run it before a restart or a reload, and in CI.",
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			jidokaConfig, err := config.LoadConfig(options.configPath)
			if err != nil {
				return err
			}
			if directory == "" {
				directory = jidokaConfig.Server.Factory
			}
			return checkFactory(directory, jidokaConfig, options.stdout)
		},
	}
	check.Flags().StringVar(&directory, "dir", "", "check this factory directory instead of server.factory in config.yaml")
	root.AddCommand(check)
	return root
}

// checkFactory loads a factory directory against a configuration, the way
// jidoka start does, and prints what loaded. When it does not load, the error
// names each problem on its own line, and jidoka exits 1.
func checkFactory(directory string, jidokaConfig config.Config, output io.Writer) error {
	loaded, err := factory.LoadFor(directory, jidokaConfig)
	if err != nil {
		return &runner.RuntimeError{Cause: fmt.Errorf("the factory does not load:\n%s", factory.WithoutDirectory(err, directory))}
	}
	fmt.Fprintf(output, "factory loads: %d pipelines, %d agents, %d automations\n", len(loaded.Pipelines), len(loaded.Agents), len(loaded.Automations))
	return nil
}

func upgradeFactory(directory string, force bool, output io.Writer) error {
	result, err := factory.Upgrade(directory, force)
	if err != nil {
		return err
	}
	if len(result.Entries) == 0 {
		fmt.Fprintln(output, "factory is up to date")
		return nil
	}
	changed := 0
	skipped := 0
	for _, entry := range result.Entries {
		switch entry.Action {
		case factory.ActionUpdated:
			changed++
			fmt.Fprintf(output, "updated %s\n", entry.Path)
		case factory.ActionCreated:
			changed++
			fmt.Fprintf(output, "created %s\n", entry.Path)
		case factory.ActionSkipped:
			skipped++
			fmt.Fprintf(output, "skipped %s (edited locally; pass --force to overwrite)\n", entry.Path)
			if entry.Diff != "" {
				fmt.Fprint(output, entry.Diff)
			}
		}
	}
	if changed > 0 {
		fmt.Fprintln(output, "Run jidoka reload to load the updated factory.")
	}
	if skipped > 0 {
		noun := "edited files were"
		if skipped == 1 {
			noun = "edited file was"
		}
		fmt.Fprintf(output, "%d %s kept; review the diff above or run jidoka factory upgrade --force to overwrite.\n", skipped, noun)
	}
	return nil
}
