package cli

import (
	"errors"

	"github.com/spf13/cobra"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
)

var statesOfEndedGroup map[tsunev1.JobGroup][]tsunev1.JobState

func groupWord(tsunev1.JobGroup) string { return "" }

func notWritten(*cobra.Command, []string) error {
	kind := failed
	kind.name, kind.exitCode = "not_written", 99
	return &failure{kind: kind, err: errors.New("this command is not written yet")}
}

func newJobCommand(options *commandOptions) *cobra.Command {
	group := newGroup("job", "Look at jobs", "Look at the jobs of a control plane.")
	group.AddCommand(newJobListCommand(options), newJobShowCommand(options), newJobLogCommand(options))
	return group
}

func newJobListCommand(_ *commandOptions) *cobra.Command {
	var server serverFlags
	var asJSON, all bool
	var repository, source string
	var groups, states []string
	var limit, offset int
	command := &cobra.Command{
		Use:   "list",
		Short: "List jobs",
		Args:  cobra.NoArgs,
		RunE:  notWritten,
	}
	command.Flags().StringVar(&repository, "repo", "", "only jobs of this repository, as owner/name")
	command.Flags().StringVar(&source, "source", "", "only jobs from this source, such as web, api or schedule")
	command.Flags().StringArrayVar(&groups, "group", nil, "only jobs of this group: needs-person, failed, working or ended. Can be repeated")
	command.Flags().StringArrayVar(&states, "state", nil, "only jobs in this state. Can be repeated")
	command.Flags().BoolVar(&all, "all", false, "list each job, also each one that failed or ended")
	command.Flags().IntVar(&limit, "limit", 50, "the most jobs to list, from 1 to 200")
	command.Flags().IntVar(&offset, "offset", 0, "how many jobs to skip")
	addJSONFlag(command, &asJSON)
	server.add(command, "API token that can read")
	return command
}

func newJobShowCommand(_ *commandOptions) *cobra.Command {
	var server serverFlags
	var asJSON bool
	command := &cobra.Command{
		Use:   "show <job>",
		Short: "Show one job, and what you can do next",
		Args:  cobra.ExactArgs(1),
		RunE:  notWritten,
	}
	addJSONFlag(command, &asJSON)
	server.add(command, "API token that can read")
	return command
}

func newJobLogCommand(_ *commandOptions) *cobra.Command {
	var server serverFlags
	var asJSON, raw bool
	var run, step string
	command := &cobra.Command{
		Use:   "log <job>",
		Short: "Print the output of a run",
		Args:  cobra.ExactArgs(1),
		RunE:  notWritten,
	}
	command.Flags().StringVar(&run, "run", "", "the run to read (default: the last run of the job)")
	command.Flags().StringVar(&step, "step", "", "only the output of this step")
	command.Flags().BoolVar(&raw, "raw", false, "print the exact bytes, also those that control a terminal")
	addJSONFlag(command, &asJSON)
	server.add(command, "API token that can read")
	return command
}
