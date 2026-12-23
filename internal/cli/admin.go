package cli

import (
	"encoding/json"
	"errors"
	"fmt"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/spf13/cobra"
)

func newAdminCommand(options *commandOptions) *cobra.Command {
	root := &cobra.Command{Use: "admin", Short: "Maintain the database"}
	root.AddCommand(&cobra.Command{
		Use:   "export-events <job-id>...",
		Short: "Write the event logs of jobs as JSON lines, for an audit",
		Long: "Write each job's whole event log to standard output, oldest event first, one JSON object a line: the " +
			"event's job, seq, type, version, actor, time and body, and the job as the event left it. A job with no events " +
			"is an error, and then the command writes nothing.",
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
	return root
}
