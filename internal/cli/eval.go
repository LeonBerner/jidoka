package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/durationpb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
)

// evalPollInterval is how often jidoka eval report --wait and compare --wait
// ask again.
var evalPollInterval = 10 * time.Second

// maxComparedEvals is how many evals jidoka eval compare takes, as many as
// EvalService/CompareEvals does.
const maxComparedEvals = 20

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
	var count, trials int32
	var dryRun bool
	start := &cobra.Command{
		Use:   "start [JOB_ID...]",
		Short: "Replay jobs with the factory on disk",
		Long: "Replay each job with the candidate factory: the factory directory of config.yaml as it is on disk now, " +
			"or --factory. With no job named, the control plane replays the --count newest jobs that are done, have a " +
			"pull request ready or failed, of the pipelines the candidate changes. With --trials, it replays each job " +
			"that many times, each replay a trial of its own. Its files are checked here first, and the control plane " +
			"checks every job before it starts any. Starting the same eval again starts only the trials it lacks. It " +
			"prints the eval's name, for jidoka eval report. With --dry-run it only checks that the candidate loads, " +
			"and reaches no control plane.",
		RunE: func(cmd *cobra.Command, jobIDs []string) error {
			directory, candidate, err := loadCandidate(options, factoryDir)
			if err != nil {
				return err
			}
			if dryRun {
				printCandidate(options.stdout, directory, candidate)
				return nil
			}
			return withEvalService(cmd.Context(), options, serverURL, token, func(client jidokav1connect.EvalServiceClient, plane controlPlane) error {
				request := connect.NewRequest(&jidokav1.StartEvalRequest{FactoryFiles: candidate.Sources, JobIds: jobIDs, Count: count, Trials: trials})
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
	start.Flags().Int32Var(&count, "count", 20, "with no job named, how many jobs to replay, from 1 to 100")
	start.Flags().Int32Var(&trials, "trials", 1, "how many times to replay each job, from 1 to 5; the jobs times the trials is at most 100")
	start.Flags().BoolVar(&dryRun, "dry-run", false, "check that the candidate loads, say what it holds, and start nothing")

	var wait bool
	report := &cobra.Command{
		Use:   "report EVAL",
		Short: "Compare each job an eval replayed with its replay",
		Long: "Print one row for each eval job, each trial of a job on a row of its own, with the job's outcome, tokens, " +
			"cost and diff size beside its eval job's, and the totals. With --wait it first waits until no eval job is " +
			"queued or running.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			reports, err := lookAtEvals(cmd.Context(), options, serverURL, token, args, wait)
			if err != nil {
				return err
			}
			printEvalReport(options.stdout, reports[0])
			return nil
		},
	}
	report.Flags().BoolVar(&wait, "wait", false, "wait until no eval job is queued or running")

	var waitAll bool
	compare := &cobra.Command{
		Use:   "compare [LABEL=]EVAL [LABEL=]EVAL...",
		Short: "Set evals side by side over the jobs they all replayed, and judge each pair",
		Long: "Print one column for each eval, over the jobs every one of them replayed: how often the merge gate would " +
			"allow its eval jobs, how often they succeeded and how often they passed their held-out tests, trial by " +
			"trial, so the noise between trials shows, then spend per job, cost per job the merge gate would allow, and " +
			"median run time. Then judge each eval against every one after it by one fixed rule: an eval is better only " +
			"when its lowest per-trial rate is above the other's highest, and otherwise they tie. The rate is the share " +
			"of eval jobs that passed their held-out tests when both evals ran held-out tests for the same jobs, and " +
			"else the share the merge gate would allow; each verdict says which. LABEL names an eval's column, such as " +
			"router=9c1e0d…. With --wait it first waits until no eval job of any of them is queued or running.",
		Args: cobra.RangeArgs(2, maxComparedEvals),
		RunE: func(cmd *cobra.Command, args []string) error {
			columns, err := parseEvalColumns(args)
			if err != nil {
				return err
			}
			names := make([]string, len(columns))
			for i, column := range columns {
				names[i] = column.name
			}
			if _, err := lookAtEvals(cmd.Context(), options, serverURL, token, names, waitAll); err != nil {
				return err
			}
			var compared *jidokav1.CompareEvalsResponse
			err = withEvalService(cmd.Context(), options, serverURL, token, func(client jidokav1connect.EvalServiceClient, plane controlPlane) error {
				request := connect.NewRequest(&jidokav1.CompareEvalsRequest{Evals: names})
				plane.authorize(request)
				response, err := client.CompareEvals(cmd.Context(), request)
				if err != nil {
					return plane.failed(err)
				}
				compared = response.Msg
				return nil
			})
			if err != nil {
				return err
			}
			if len(compared.JobIds) == 0 {
				return errors.New("no job was replayed by every eval named, so there is nothing to compare")
			}
			printEvalComparison(options.stdout, compared, columns)
			return nil
		},
	}
	compare.Flags().BoolVar(&waitAll, "wait", false, "wait until no eval job of any eval named is queued or running")

	command.AddCommand(start, report, compare)
	return command
}

// lookAtEvals gets each eval of names, and with wait looks again every
// evalPollInterval until no eval job of any of them is queued or running. Each
// look dials again, so a token the command makes for itself lives for one call
// however long the evals take. A wait of hours rides out a control plane that
// times out or cannot be reached once it has answered, but a first look that
// fails ends it, since that is more often a wrong URL than a busy server.
func lookAtEvals(ctx context.Context, options *commandOptions, serverURL, token string, names []string, wait bool) ([]*jidokav1.GetEvalResponse, error) {
	answered := false
	for {
		reports := make([]*jidokav1.GetEvalResponse, 0, len(names))
		err := withEvalService(ctx, options, serverURL, token, func(client jidokav1connect.EvalServiceClient, plane controlPlane) error {
			for _, name := range names {
				request := connect.NewRequest(&jidokav1.GetEvalRequest{Eval: name})
				plane.authorize(request)
				response, err := client.GetEval(ctx, request)
				if err != nil {
					return plane.failed(err)
				}
				reports = append(reports, response.Msg)
			}
			return nil
		})
		var failure *connect.Error
		switch {
		case err == nil:
			answered = true
			if !wait || !slices.ContainsFunc(reports, evalGoing) {
				return reports, nil
			}
		case wait && answered && errors.As(err, &failure) &&
			(failure.Code() == connect.CodeUnavailable || failure.Code() == connect.CodeDeadlineExceeded):
			fmt.Fprintf(options.stderr, "jidoka: the control plane did not answer, so asking again in %s: %v\n", evalPollInterval, err)
		default:
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(evalPollInterval):
		}
	}
}

// loadCandidate loads the candidate factory from directory, or from the
// factory directory of config.yaml, with the check the control plane makes
// again. It returns the directory it read.
func loadCandidate(options *commandOptions, directory string) (string, *factory.Factory, error) {
	if directory == "" {
		cfg, err := config.LoadConfig(options.configPath)
		if err != nil {
			return "", nil, err
		}
		directory = cfg.Server.Factory
	}
	loaded, err := factory.Load(directory)
	if err != nil {
		return "", nil, fmt.Errorf("the candidate factory in %s: %w", directory, err)
	}
	return directory, loaded, nil
}

// printCandidate says that a candidate loads and what it holds.
func printCandidate(out io.Writer, directory string, candidate *factory.Factory) {
	skills := 0
	for path := range candidate.Sources {
		if strings.HasPrefix(path, "skills/") {
			skills++
		}
	}
	fmt.Fprintf(out, "The candidate factory in %s loads: %s, %s and %s. Started nothing.\n", directory,
		evalCount(len(candidate.Pipelines), "pipeline", "pipelines"), evalCount(len(candidate.Agents), "agent", "agents"),
		evalCount(skills, "file in skills/", "files in skills/"))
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
	fmt.Fprintf(out, "Started eval %s with %s:\n", started.Eval, evalCount(len(started.Jobs), "eval job", "eval jobs"))
	for _, pair := range started.Jobs {
		fmt.Fprintf(out, "  %s → %s, trial %d\n", pair.OriginalJobId, pair.EvalJobId, pair.Trial)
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

// printEvalReport prints one row for each eval job, each figure as the job's,
// an arrow, and its eval job's, then the control plane's totals. Each total is
// a fraction of its side's jobs, since the live side counts each job once and
// the candidate side each trial.
func printEvalReport(out io.Writer, report *jidokav1.GetEvalResponse) {
	eval := report.GetEval()
	fmt.Fprintf(out, "Eval %s: %s, %d ended\n\n", eval.GetName(), evalCount(int(eval.GetJobs()), "eval job", "eval jobs"), eval.GetEnded())
	table := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "JOB\tTRIAL\tEVAL JOB\tOUTCOME\tTOKENS\tCOST\tDIFF\tHELD-OUT TESTS")
	for _, row := range report.Rows {
		fmt.Fprintf(table, "%s\t%d\t%s\t%s\t%s\t%s\t%s\t%s\n", row.Original.GetJobId(), row.Trial, row.Eval.GetJobId(),
			evalCompared(evalState(row.Original), evalState(row.Eval)),
			evalCompared(fmt.Sprint(row.Original.GetTokens()), fmt.Sprint(row.Eval.GetTokens())),
			evalCompared(evalDollars(row.Original.Cost), evalDollars(row.Eval.Cost)),
			evalCompared(evalDiff(row.Original.GetChange()), evalDiff(row.Eval.GetChange())),
			evalHoldout(row.Eval))
	}
	_ = table.Flush()

	live, candidate := eval.GetLive(), eval.GetCandidate()
	fmt.Fprintf(out, "\nLive factory (%s) → candidate (%s that ended):\n",
		evalCount(int(live.GetJobs()), "job", "jobs"), evalCount(int(candidate.GetJobs()), "eval job", "eval jobs"))
	totals := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	fmt.Fprintf(totals, "  Succeeded\t%s\n", evalCompared(evalOutOf(live.GetSucceeded(), live.GetJobs()), evalOutOf(candidate.GetSucceeded(), candidate.GetJobs())))
	fmt.Fprintf(totals, "  Merge gate allows\t%s\n", evalCompared(evalOutOf(live.GetMergeGateAllows(), live.GetJobs()), evalOutOf(candidate.GetMergeGateAllows(), candidate.GetJobs())))
	fmt.Fprintf(totals, "  Median run time\t%s\n", evalCompared(evalDuration(live.GetMedianRunTime()), evalDuration(candidate.GetMedianRunTime())))
	fmt.Fprintf(totals, "  Spend per job\t%s\n", evalCompared(evalDollars(live.SpendPerJob), evalDollars(candidate.SpendPerJob)))
	fmt.Fprintf(totals, "  Held-out tests passed\t%s\n", evalCompared("-", heldOutOf(candidate.GetHoldoutPassed(), candidate.GetHoldoutCounted())))
	_ = totals.Flush()
}

// evalHoldout is what an eval job's held-out tests did, or - when it ran none.
func evalHoldout(outcome *jidokav1.EvalOutcome) string {
	switch outcome.GetHoldout() {
	case jidokav1.EvalHoldout_EVAL_HOLDOUT_PASSED:
		return "passed"
	case jidokav1.EvalHoldout_EVAL_HOLDOUT_FAILED:
		return "failed"
	}
	return "-"
}

func evalCompared(before, after string) string { return before + " → " + after }

// evalOutOf is a count of a side's jobs as a fraction of them, such as 3/5.
func evalOutOf(count, jobs int32) string { return fmt.Sprintf("%d/%d", count, jobs) }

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

// evalDuration is a length to the second, or "-" when nothing was measured.
func evalDuration(length *durationpb.Duration) string {
	if length == nil {
		return "-"
	}
	return length.AsDuration().Round(time.Second).String()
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
