package cli

import (
	"errors"

	"github.com/spf13/cobra"
)

type startFlags struct {
	file, repository, pipeline, base, title, key string
	issue                                        int32
	inputs, runsOn                               []string
}

func newJobStartCommand(*commandOptions) *cobra.Command {
	var server serverFlags
	var flags startFlags
	var asJSON bool
	command := &cobra.Command{
		Use:   "start [prompt | -]",
		Short: "Start a job",
		RunE:  func(*cobra.Command, []string) error { return errNotWritten() },
	}
	command.Flags().StringVar(&flags.file, "file", "", "")
	command.Flags().Int32Var(&flags.issue, "issue", 0, "")
	command.Flags().StringVar(&flags.repository, "repo", "", "")
	command.Flags().StringVar(&flags.pipeline, "pipeline", "", "")
	command.Flags().StringVar(&flags.base, "base", "", "")
	command.Flags().StringVar(&flags.title, "title", "", "")
	command.Flags().StringArrayVar(&flags.inputs, "input", nil, "")
	command.Flags().StringArrayVar(&flags.runsOn, "runs-on", nil, "")
	command.Flags().StringVar(&flags.key, "key", "", "")
	addJSONFlag(command, &asJSON)
	server.add(command, "API token that can start jobs")
	return command
}

func errNotWritten() error {
	kind := failed
	kind.name, kind.exitCode = "not_written", 99
	return &failure{kind: kind, err: errors.New("this command is not written yet")}
}
