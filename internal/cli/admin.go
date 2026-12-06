package cli

import (
	"fmt"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/spf13/cobra"
)

func newAdminCommand(options *commandOptions) *cobra.Command {
	root := &cobra.Command{Use: "admin", Short: "Maintain the database"}
	root.AddCommand(&cobra.Command{
		Use:   "rebuild-projections",
		Short: "Rebuild the job tables the board, the job page and the stats read from the job event log",
		Long: "Rebuild the jobs table and the human touches from each job's event log, which is where they come from. " +
			"A job whose row or touches differ from its log is written to match it. A job whose log was written before " +
			"events carried the job is skipped. It is safe to run while the control plane runs, and a second run changes nothing.",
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
	return root
}
