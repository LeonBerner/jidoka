package cli

import (
	"fmt"
	"io"

	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/runner"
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
			tsuneConfig, err := loadConfig(options)
			if err != nil {
				return err
			}
			return upgradeFactory(tsuneConfig.Server.Factory, force, options.stdout)
		},
	}
	upgrade.Flags().BoolVar(&force, "force", false, "overwrite edited files with the shipped versions")
	root.AddCommand(upgrade)
	var directory string
	check := &cobra.Command{
		Use:   "check",
		Short: "Check that the factory loads against config.yaml, with no server and no database",
		Long: "Load config.yaml and the factory as tsune start does: the built-in files of this program, with those of\n" +
			"the factory directory over them. Print every problem, or what the factory directory replaces and adds.\n" +
			"Run it before a restart or a reload, and in CI. A control plane that runs another version of Tsune has\n" +
			"its own built-in files.",
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			tsuneConfig, err := loadConfig(options)
			if err != nil {
				return err
			}
			folder := tsuneConfig.Server.FactoryFolder()
			if directory != "" {
				folder = factory.Folder{Path: directory, NamedBy: "--dir"}
			}
			return checkFactory(folder, tsuneConfig, options.stdout)
		},
	}
	check.Flags().StringVar(&directory, "dir", "", "check this factory directory instead of server.factory in config.yaml")
	root.AddCommand(check)
	return root
}

func checkFactory(folder factory.Folder, tsuneConfig config.Config, output io.Writer) error {
	loaded, err := factory.LoadFor(folder, tsuneConfig.Server.EffectiveDefaultPipeline(), tsuneConfig.Repositories())
	if err != nil {
		return &runner.RuntimeError{Cause: fmt.Errorf("the factory does not load:\n%s", factory.WithoutDirectory(err, folder.Path))}
	}
	fmt.Fprintf(output, "factory loads: %s, %s, %s\n", evalCount(len(loaded.Pipelines), "pipeline", "pipelines"),
		evalCount(len(loaded.Agents), "agent", "agents"), evalCount(len(loaded.Automations), "automation", "automations"))
	fmt.Fprintln(output, loaded.Folder.Summary())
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
		fmt.Fprintln(output, "Run tsune reload to load the updated factory.")
	}
	if skipped > 0 {
		noun := "edited files were"
		if skipped == 1 {
			noun = "edited file was"
		}
		fmt.Fprintf(output, "%d %s kept; review the diff above or run tsune factory upgrade --force to overwrite.\n", skipped, noun)
	}
	return nil
}
