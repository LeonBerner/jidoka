package cli

import (
	"errors"

	"github.com/spf13/cobra"
)

type rerunFlags struct {
	from   string
	tokens int64
	usd    float64
}

type forkFlags struct{ file, key string }

func addJobChangeCommands(group *cobra.Command, _ *commandOptions) {
	stub := func(use, short, access string, addFlags func(*cobra.Command)) {
		var server serverFlags
		var asJSON bool
		command := &cobra.Command{Use: use, Short: short, RunE: func(*cobra.Command, []string) error {
			kind := failed
			kind.name, kind.exitCode = "not_written", 99
			return &failure{kind: kind, err: errors.New("this command is not written yet")}
		}}
		addFlags(command)
		addJSONFlag(command, &asJSON)
		server.add(command, access)
		group.AddCommand(command)
	}
	var rerun rerunFlags
	var fork forkFlags
	var yes bool
	stub("cancel <job>", "Cancel a job", "API token that can run jobs", func(*cobra.Command) {})
	stub("rerun <job>", "Run a job again", "API token that can run jobs", func(command *cobra.Command) {
		command.Flags().StringVar(&rerun.from, "from", "", "")
		command.Flags().Int64Var(&rerun.tokens, "budget-tokens", 0, "")
		command.Flags().Float64Var(&rerun.usd, "budget-usd", 0, "")
	})
	stub("reply <job> <message | ->", "Send a message to a job", "API token that can run jobs", func(*cobra.Command) {})
	stub("fork <job> [prompt | -]", "Start a job from the start commit of another job", "API token that can start jobs", func(command *cobra.Command) {
		command.Flags().StringVar(&fork.file, "file", "", "")
		command.Flags().StringVar(&fork.key, "key", "", "")
	})
	stub("delete <job>", "Delete the record of a job", "API token of an admin", func(command *cobra.Command) {
		command.Flags().BoolVar(&yes, "yes", false, "")
	})
}
