package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/spf13/cobra"
)

func newAdminCommand(options *commandOptions) *cobra.Command {
	root := &cobra.Command{Use: "admin", Short: "Maintain the database"}
	root.AddCommand(&cobra.Command{
		Use:   "rebuild-projections",
		Short: "Rebuild the job tables that the board, the job page and the stats read, from the job event log",
		Long: "Rebuild the jobs table and the human touches from each job's event log, which is where they come from. " +
			"The command writes a job whose row or touches differ from its log to match the log. It skips a job whose log " +
			"Jidoka wrote before events carried the job. It is safe to run while the control plane runs, and a second run changes nothing.",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			db, err := openDatabase(options)
			if err != nil {
				return err
			}
			defer db.Close()
			rebuilt, err := jobstore.New(db, runstore.New(db)).RebuildProjections(command.Context())
			if err != nil {
				return err
			}
			fmt.Fprintf(options.stdout, "rebuilt %d jobs from their event logs: %d changed, %d skipped", rebuilt.Jobs, rebuilt.Changed, rebuilt.Skipped)
			if rebuilt.Skipped > 0 {
				fmt.Fprint(options.stdout, " (their logs predate projections)")
			}
			fmt.Fprintln(options.stdout)
			return nil
		},
	})
	root.AddCommand(&cobra.Command{
		Use:   "export-events <job-id>...",
		Short: "Write the event logs of jobs as JSON lines, for an audit",
		Long: "Write each job's whole event log to standard output, oldest event first, one JSON object a line: the " +
			"event's job, seq, type, version, actor, time and body, and the job as the event left it. import-events " +
			"reads the lines back into another database. A job with no events is an error, and then the command writes nothing.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(command *cobra.Command, ids []string) error {
			db, err := openDatabase(options)
			if err != nil {
				return err
			}
			defer db.Close()
			store := jobstore.New(db, runstore.New(db))
			var events []jobstore.ExportedEvent
			for _, id := range ids {
				log, err := store.ExportEvents(command.Context(), id)
				if errors.Is(err, jobstore.ErrNotFound) {
					return fmt.Errorf("job %s has no events", id)
				}
				if err != nil {
					return err
				}
				events = append(events, log...)
			}
			encoder := json.NewEncoder(options.stdout)
			for _, event := range events {
				if err := encoder.Encode(event); err != nil {
					return err
				}
			}
			return nil
		},
	})
	root.AddCommand(&cobra.Command{
		Use:   "import-events [file|-]",
		Short: "Write exported event logs into this database and rebuild their jobs from them",
		Long: "Read the JSON lines that export-events wrote, from the file, or from standard input when there is no file or it is -. " +
			"Write each job's event log into this database. The command rebuilds the job's row and touches from its log, as " +
			"rebuild-projections does. The job's entries and runs are not in the log, and the command sends nothing. The command " +
			"checks every log before it writes any: its seq must run from 1 with no gap, and its last event must carry the job. " +
			"A job that already has the same log stays the same, so a second run changes nothing. A job that is here with a " +
			"different log is an error.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			input := options.stdin
			if len(args) == 1 && args[0] != "-" {
				file, err := os.Open(args[0])
				if err != nil {
					return err
				}
				defer file.Close()
				input = file
			}
			events, err := readExportedEvents(input)
			if err != nil {
				return err
			}
			db, err := openDatabase(options)
			if err != nil {
				return err
			}
			defer db.Close()
			imported, err := jobstore.New(db, runstore.New(db)).ImportEvents(command.Context(), events)
			if err != nil {
				return err
			}
			fmt.Fprintf(options.stdout, "imported %d jobs: %d new, %d unchanged\n", imported.New+imported.Unchanged, imported.New, imported.Unchanged)
			return nil
		},
	})
	return root
}

// A field readExportedEvents does not know is an error, so nothing in the file is dropped unseen.
func readExportedEvents(input io.Reader) ([]jobstore.ExportedEvent, error) {
	decoder := json.NewDecoder(input)
	decoder.DisallowUnknownFields()
	var events []jobstore.ExportedEvent
	for {
		var event jobstore.ExportedEvent
		err := decoder.Decode(&event)
		if errors.Is(err, io.EOF) {
			return events, nil
		}
		if err != nil {
			return nil, fmt.Errorf("event %d of the input: %w", len(events)+1, err)
		}
		events = append(events, event)
	}
}
