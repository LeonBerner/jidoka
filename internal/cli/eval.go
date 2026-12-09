package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"text/tabwriter"
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
)

// evalPollInterval is how often jidoka eval report --wait asks again.
const evalPollInterval = 10 * time.Second

func newEvalCommand(options *commandOptions) *cobra.Command {
	var serverURL, token string
	command := &cobra.Command{
		Use:   "eval",
		Short: "Replay past jobs with a candidate factory and compare what they did",
		Long: "Try a change to the factory on real past work before it reaches every job. jidoka eval start replays " +
			"jobs with the factory directory as it is on disk now, each from the commit it started from, as eval jobs " +
			"that Jidoka never merges and that start no linked job and tell no tracker or webhook. jidoka eval report " +
			"compares each job with its replay.",
	}
	command.PersistentFlags().StringVar(&serverURL, "url", "", "control plane URL (default $JIDOKA_URL or from config.yaml)")
	command.PersistentFlags().StringVar(&token, "token", "", "operator API token (default $JIDOKA_TOKEN or local database)")

	var factoryDir string
	start := &cobra.Command{
		Use:   "start JOB_ID...",
		Short: "Replay jobs with the factory on disk",
		Long: "Replay each job with the candidate factory: the factory directory of config.yaml as it is on disk now, " +
			"or --factory. Its files are checked here first, and the control plane checks every job before it starts " +
			"any. It prints the eval's name, for jidoka eval report.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, jobIDs []string) error {
			files, err := candidateFiles(options, factoryDir)
			if err != nil {
				return err
			}
			return withEvalService(cmd.Context(), options, serverURL, token, func(client jidokav1connect.EvalServiceClient, plane controlPlane) error {
				request := connect.NewRequest(&jidokav1.StartEvalRequest{FactoryFiles: files, JobIds: jobIDs})
				plane.authorize(request)
				response, err := client.StartEval(cmd.Context(), request)
				if err != nil {
					return plane.failed(err)
				}
				printEvalStarted(options.stdout, response.Msg)
				return nil
			})
		},
	}
	start.Flags().StringVar(&factoryDir, "factory", "", "candidate factory directory (default: the factory of config.yaml)")

	var wait bool
	report := &cobra.Command{
		Use:   "report EVAL",
		Short: "Compare each job an eval replayed with its replay",
		Long: "Print one row for each job the eval replayed, with its outcome, tokens, cost and diff size beside its " +
			"eval job's, and the totals. With --wait it first waits until no eval job is queued or running.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Each look dials again, so a token the command makes for itself
			// lives for one call however long the eval takes.
			for {
				var report *jidokav1.GetEvalResponse
				err := withEvalService(cmd.Context(), options, serverURL, token, func(client jidokav1connect.EvalServiceClient, plane controlPlane) error {
					request := connect.NewRequest(&jidokav1.GetEvalRequest{Eval: args[0]})
					plane.authorize(request)
					response, err := client.GetEval(cmd.Context(), request)
					if err != nil {
						return plane.failed(err)
					}
					report = response.Msg
					return nil
				})
				if err != nil {
					return err
				}
				if !wait || !evalGoing(report) {
					printEvalReport(options.stdout, report)
					return nil
				}
				select {
				case <-cmd.Context().Done():
					return cmd.Context().Err()
				case <-time.After(evalPollInterval):
				}
			}
		},
	}
	report.Flags().BoolVar(&wait, "wait", false, "wait until no eval job is queued or running")

	command.AddCommand(start, report)
	return command
}

// candidateFiles reads the candidate factory's files, after checking that they
// load as a factory. The control plane checks them again.
func candidateFiles(options *commandOptions, directory string) (map[string]string, error) {
	if directory == "" {
		cfg, err := config.LoadConfig(options.configPath)
		if err != nil {
			return nil, err
		}
		directory = cfg.Server.Factory
	}
	loaded, err := factory.Load(directory)
	if err != nil {
		return nil, fmt.Errorf("the candidate factory in %s: %w", directory, err)
	}
	return loaded.Sources, nil
}

func withEvalService(ctx context.Context, options *commandOptions, flagURL, flagToken string, call func(jidokav1connect.EvalServiceClient, controlPlane) error) error {
	plane, err := dialControlPlane(ctx, options, flagURL, flagToken, "eval")
	if err != nil {
		return err
	}
	defer plane.close()
	return call(jidokav1connect.NewEvalServiceClient(&http.Client{Timeout: operatorCallTimeout}, plane.url+"/api"), plane)
}

func printEvalStarted(out io.Writer, started *jidokav1.StartEvalResponse) {
	fmt.Fprintf(out, "Started eval %s with %s:\n", started.Eval, evalCount(len(started.Jobs), "job", "jobs"))
	for _, pair := range started.Jobs {
		fmt.Fprintf(out, "  %s → %s\n", pair.OriginalJobId, pair.EvalJobId)
	}
	fmt.Fprintf(out, "Compare them with: jidoka eval report --wait %s\n", started.Eval)
}

// evalGoing reports whether an eval job is still queued or running.
func evalGoing(report *jidokav1.GetEvalResponse) bool {
	for _, row := range report.Rows {
		switch row.Eval.GetState() {
		case jidokav1.JobState_JOB_STATE_QUEUED, jidokav1.JobState_JOB_STATE_RUNNING:
			return true
		}
	}
	return false
}

// printEvalReport prints one row for each job the eval replayed, each figure as
// the job's, an arrow, and its eval job's, then the totals.
func printEvalReport(out io.Writer, report *jidokav1.GetEvalResponse) {
	fmt.Fprintf(out, "Eval %s: %s\n\n", report.Eval, evalCount(len(report.Rows), "job", "jobs"))
	table := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "JOB\tEVAL JOB\tOUTCOME\tTOKENS\tCOST\tDIFF")
	var before, after evalTotals
	for _, row := range report.Rows {
		before.add(row.Original)
		after.add(row.Eval)
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", row.Original.GetJobId(), row.Eval.GetJobId(),
			evalCompared(evalState(row.Original), evalState(row.Eval)),
			evalCompared(fmt.Sprint(row.Original.GetTokens()), fmt.Sprint(row.Eval.GetTokens())),
			evalCompared(evalDollars(row.Original.Cost), evalDollars(row.Eval.Cost)),
			evalCompared(evalDiff(row.Original.GetChange()), evalDiff(row.Eval.GetChange())))
	}
	fmt.Fprintf(table, "TOTAL\t\t%s\t%s\t%s\t%s\n",
		evalCompared(fmt.Sprintf("%d succeeded", before.succeeded), fmt.Sprintf("%d succeeded", after.succeeded)),
		evalCompared(fmt.Sprint(before.tokens), fmt.Sprint(after.tokens)),
		evalCompared(evalDollars(before.totalCost()), evalDollars(after.totalCost())),
		evalCompared(evalLines(before.added, before.deleted), evalLines(after.added, after.deleted)))
	_ = table.Flush()
}

// evalTotals adds up one side of an eval.
type evalTotals struct {
	// succeeded counts the jobs that ended done or with a pull request.
	succeeded int
	tokens    int64
	// cost adds up the costs reported, and costed says whether any job reported one.
	cost           float64
	costed         bool
	added, deleted int64
}

func (t *evalTotals) add(outcome *jidokav1.EvalOutcome) {
	switch outcome.GetState() {
	case jidokav1.JobState_JOB_STATE_DONE, jidokav1.JobState_JOB_STATE_PR_READY:
		t.succeeded++
	}
	t.tokens += outcome.GetTokens()
	if outcome.Cost != nil {
		t.cost += outcome.GetCost()
		t.costed = true
	}
	t.added += outcome.GetChange().GetAdditions()
	t.deleted += outcome.GetChange().GetDeletions()
}

// totalCost is the total, or nil when no job reported a cost.
func (t evalTotals) totalCost() *float64 {
	if !t.costed {
		return nil
	}
	return &t.cost
}

func evalCompared(before, after string) string { return before + " → " + after }

// evalState is a job's state as the job page names it, or deleted.
func evalState(outcome *jidokav1.EvalOutcome) string {
	if outcome.GetState() == jidokav1.JobState_JOB_STATE_UNSPECIFIED {
		return "deleted"
	}
	return strings.ToLower(strings.TrimPrefix(outcome.GetState().String(), "JOB_STATE_"))
}

// dollars is a cost, or "-" when none was reported.
func evalDollars(cost *float64) string {
	if cost == nil {
		return "-"
	}
	return fmt.Sprintf("$%.2f", *cost)
}

func evalDiff(change *jidokav1.EvalChange) string {
	if change == nil {
		return "-"
	}
	return evalLines(change.Additions, change.Deletions) + " in " + evalCount(int(change.Files), "file", "files")
}

func evalLines(added, deleted int64) string { return fmt.Sprintf("+%d -%d", added, deleted) }

func evalCount(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
