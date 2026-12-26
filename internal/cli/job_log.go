package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/platform/termtext"
)

// Each line of a step starts with "=", so no line of the output does.
const stepLineStart = "== step "

type logQuery struct {
	run, step   string
	asJSON, raw bool
}

func newJobLogCommand(options *commandOptions) *cobra.Command {
	var server serverFlags
	var query logQuery
	command := &cobra.Command{
		Use:   "log <job>",
		Short: "Print the output of a run",
		Long: "Print what the last run of a job printed until now, with a line before each step. The command removes what controls a terminal, " +
			"such as colours. With --json, it prints each event of the run as JSON on a line of its own. " + jobNameHelp,
		Args: oneJob,
		RunE: func(command *cobra.Command, args []string) error {
			if query.raw && query.asJSON {
				return wrongUse(errors.New("give --raw or --json, not both"))
			}
			return runJobLog(command.Context(), options, server, args[0], query)
		},
	}
	command.Flags().StringVar(&query.run, "run", "", "the run to read (default: the last run of the job)")
	command.Flags().StringVar(&query.step, "step", "", "only the output of this step")
	command.Flags().BoolVar(&query.raw, "raw", false, "print the exact bytes, also those that control a terminal")
	addJSONFlag(command, &query.asJSON)
	server.add(command, "API token that can read")
	return command
}

func runJobLog(ctx context.Context, options *commandOptions, server serverFlags, name string, query logQuery) error {
	found, err := findJob(ctx, options, server, name)
	if err != nil {
		return err
	}
	runs := found.page.GetRuns()
	at := len(runs) - 1
	if query.run != "" {
		at = slices.IndexFunc(runs, func(run *tsunev1.Run) bool { return run.GetId() == query.run })
		if at < 0 {
			return &failure{kind: notFound, err: fmt.Errorf("job %s has no run %q", found.id, query.run)}
		}
	}
	log := &runLog{options: options, query: query, text: termtext.Log{Reserved: '='}}
	if at >= 0 {
		client := newClient(found.plane, operatorCallTimeout, tsunev1connect.NewRunServiceClient)
		if err := log.read(ctx, client, runs[at]); err != nil {
			return err
		}
	}
	gone := at >= 0 && !log.hasEvents && hasEnded(runs[at])
	if gone {
		for _, step := range runs[at].GetSteps() {
			log.steps = append(log.steps, step.GetName())
		}
	}
	if query.step != "" && !slices.Contains(log.steps, query.step) {
		return &failure{kind: notFound, err: fmt.Errorf("the run has no step %q. %s", query.step, stepsStarted(log.steps))}
	}
	if log.wrote || query.asJSON {
		return nil
	}
	said := "The run has no output."
	switch {
	case at < 0:
		said = "The job has no run yet, so it has no output."
	case gone:
		said = "The run has no output now. The control plane deletes the output of an old run, as its setting server.retention_days says."
	case query.step != "":
		said = "The step has no output."
	case at > 0 && runs[at].GetStartedAt() == nil:
		said = fmt.Sprintf("The last run did not start yet. For the run before it, use tsune job log %s --run %s%s",
			found.id, shellWord(termtext.OneLine(runs[at-1].GetId())), found.flags)
	}
	fmt.Fprintln(options.stderr, said)
	return nil
}

func hasEnded(run *tsunev1.Run) bool {
	switch run.GetState() {
	case tsunev1.RunState_RUN_STATE_QUEUED, tsunev1.RunState_RUN_STATE_RUNNING, tsunev1.RunState_RUN_STATE_WAITING:
		return false
	}
	return run.GetStartedAt() != nil
}

func stepsStarted(steps []string) string {
	if len(steps) == 0 {
		return "It started no step yet"
	}
	return "It started these steps: " + termtext.OneLine(strings.Join(steps, ", "))
}

type runLog struct {
	options *commandOptions
	query   logQuery
	text    termtext.Log
	steps   []string
	wrote   bool

	hasEvents bool
}

func (l *runLog) read(ctx context.Context, client tsunev1connect.RunServiceClient, run *tsunev1.Run) error {
	stillWrites := run.GetState() == tsunev1.RunState_RUN_STATE_RUNNING || run.GetState() == tsunev1.RunState_RUN_STATE_QUEUED
	for after := int64(0); ; {
		response, err := client.ListRunEvents(ctx, connect.NewRequest(&tsunev1.ListRunEventsRequest{RunId: run.GetId(), AfterCursor: after}))
		if err != nil {
			return errors.Join(err, l.write(l.text.End()))
		}
		page := response.Msg
		l.hasEvents = l.hasEvents || len(page.Events) > 0
		if err := l.print(page.Events); err != nil {
			return err
		}
		// A run that writes all the time could keep a reader of each last page forever.
		if len(page.Events) == 0 || page.NextCursor <= after || stillWrites && len(page.Events) < runnerv1.MaxRunEventBatch {
			break
		}
		after = page.NextCursor
	}
	return l.write(l.text.End())
}

func (l *runLog) print(events []*tsunev1.RunEvent) error {
	var page strings.Builder
	var notes []string
	for _, event := range events {
		started := event.Type == "step.started"
		if started {
			l.steps = append(l.steps, strings.TrimPrefix(event.Message, "name="))
		}
		cut := event.Type == "process.output_truncated"
		if cut && !l.query.asJSON {
			notes = append(notes, "The runner did not keep all of the output: "+termtext.OneLine(event.Message))
		}
		inStep := l.query.step == "" || len(l.steps) > 0 && l.steps[len(l.steps)-1] == l.query.step
		switch {
		case l.query.asJSON && (inStep || cut):
			line, err := encodeJSON(apiMessage{event}, "")
			if err != nil {
				return err
			}
			page.WriteString(line)
		case l.query.asJSON || !inStep:
		case started && !l.query.raw:
			page.WriteString(l.text.End())
			if l.query.step == "" {
				page.WriteString(stepLineStart + termtext.OneLine(l.steps[len(l.steps)-1]) + " ==\n")
			}
		case event.Type == "process.output" && l.query.raw:
			page.Write(event.Data)
		case event.Type == "process.output":
			page.WriteString(l.text.Clean(event.Data))
		}
	}
	if err := l.write(page.String()); err != nil {
		return err
	}
	for _, note := range notes {
		fmt.Fprintln(l.options.stderr, note)
	}
	return nil
}

func (l *runLog) write(text string) error {
	if text == "" {
		return nil
	}
	l.wrote = true
	return writeAnswer(l.options.stdout, text)
}
