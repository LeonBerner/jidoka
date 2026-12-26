package cli

import "github.com/spf13/cobra"

func newProjectCommand(options *commandOptions) *cobra.Command {
	group := newGroup("project", "Connect repositories", "")
	group.AddCommand(newProjectListCommand(options), newProjectAddCommand(options), newProjectRemoveCommand(options))
	return group
}

func newProjectListCommand(*commandOptions) *cobra.Command {
	return unwrittenProjectCommand("list", "List the connected repositories")
}

func newProjectAddCommand(*commandOptions) *cobra.Command {
	return unwrittenProjectCommand("add <repository>", "Connect a repository")
}

func newProjectRemoveCommand(*commandOptions) *cobra.Command {
	return unwrittenProjectCommand("remove <repository>", "Disconnect a repository")
}

func unwrittenProjectCommand(use, short string) *cobra.Command {
	var server serverFlags
	var asJSON bool
	command := &cobra.Command{Use: use, Short: short, RunE: func(*cobra.Command, []string) error { return errNotWritten() }}
	addJSONFlag(command, &asJSON)
	server.add(command, "API token of an admin")
	return command
}
