package cli

import (
	"cmp"
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/durationpb"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/jobwords"
	"github.com/LeonBerner/tsune/internal/platform/termtext"
)

var evalPollInterval = 10 * time.Second

const (
	maxComparedEvals = 20
	evalPatience     = 10 * time.Minute
)

func newEvalCommand(options *commandOptions) *cobra.Command {
	var server serverFlags
	command := newGroup("eval", "Replay past jobs with a candidate factory and compare what they did",
		"Try a change to the factory on real past work before it reaches every job. tsune eval start replays "+
			"jobs with the factory directory as it is on disk now, each from the commit it started from. It replays them "+
			"as eval jobs. Tsune never merges an eval job, and an eval job starts no linked job and tells no tracker or "+
			"webhook. tsune eval report compares each job with its replay.")

	var factoryDir string
	var count, trials int32
	var dryRun, folderOnly, startJSON bool
	start := &cobra.Command{
		Use:   "start [JOB_ID...]",
		Short: "Replay jobs with the factory on disk",
		Long: "Replay each job with the candidate factory: the factory directory of config.yaml as it is on disk now, " +
			"or --factory, over the built-in files. With no job named, the control plane replays the --count newest jobs " +
			"of the pipelines that the candidate changes. It picks jobs that are done, have a pull request ready or " +
			"failed. With --trials, it replays each job that many times, each replay a trial of its own. The command " +
			"checks the candidate's files here first, " +
			"and the control plane checks every job before it starts any. If you start the same eval again, it starts only " +
			"the trials that it lacks. The command prints the eval's name, for tsune eval report. With --dry-run it only " +
			"checks that the candidate loads, and reaches no control plane.",
		RunE: func(cmd *cobra.Command, jobIDs []string) error {
			directory, candidate, err := loadCandidate(options, factoryDir, folderOnly)
			if err != nil {
				return err
			}
			if dryRun {
				holds := countCandidate(directory, candidate)
				return printAnswer(options.stdout, startJSON, holds, func(out io.Writer) { printCandidate(out, holds) })
			}
			client, err := dialEvals(cmd.Context(), options, server)
			if err != nil {
				return err
			}
			response, err := client.StartEval(cmd.Context(), connect.NewRequest(&tsunev1.StartEvalRequest{FactoryFiles: candidate.Sources, JobIds: jobIDs, Count: count, Trials: trials}))
			if err != nil {
				return err
			}
			return printAnswer(options.stdout, startJSON, response.Msg, func(out io.Writer) {
				printEvalStarted(out, response.Msg, configFlag(options.configPath))
			})
		},
	}
	start.Flags().StringVar(&factoryDir, "factory", "", "candidate factory directory (default: the factory of config.yaml)")
	start.Flags().Int32Var(&count, "count", 20, "with no job named, how many jobs to replay, from 1 to 100")
	start.Flags().Int32Var(&trials, "trials", 1, "how many times to replay each job, from 1 to 5. The jobs times the trials is at most 100")
	start.Flags().BoolVar(&folderOnly, "folder-only", false, "read the candidate from its directory alone, with no built-in file under it")
	_ = start.Flags().MarkHidden("folder-only")
	start.Flags().BoolVar(&dryRun, "dry-run", false, "check that the candidate loads, say what it holds, and start nothing")
	addJSONFlag(start, &startJSON)

	var wait, reportJSON bool
	report := &cobra.Command{
		Use:   "report EVAL",
		Short: "Compare each job that an eval replayed with its replay",
		Long: "Print one row for each eval job, with each trial of a job on a row of its own. Each row sets the job's " +
			"outcome, tokens, cost and diff size beside its eval job's. Then print the totals. With --wait the command " +
			"first waits until no eval job is queued or running.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			reports, err := lookAtEvals(cmd.Context(), options, server, args, wait)
			if err != nil {
				return err
			}
			return printAnswer(options.stdout, reportJSON, reports[0], func(out io.Writer) { printEvalReport(out, reports[0]) })
		},
	}
	report.Flags().BoolVar(&wait, "wait", false, "wait until no eval job is queued or running")
	addJSONFlag(report, &reportJSON)

	var waitAll, compareJSON bool
	compare := &cobra.Command{
		Use:   "compare [LABEL=]EVAL [LABEL=]EVAL...",
		Short: "Set evals side by side over the jobs that they all replayed, and judge each pair",
		Long: "Print one column for each eval, over the jobs that every one of them replayed. Each column shows these:\n" +
			"  - how often the merge gate would allow its eval jobs, trial by trial\n" +
			"  - how often they succeeded, trial by trial\n" +
			"  - how often they passed their held-out tests, trial by trial\n" +
			"  - spend per job, cost per job that the merge gate would allow, and median run time\n" +
			"The rates show trial by trial, so the noise between trials shows.\n\n" +
			"Then judge each eval against every one after it by one fixed rule. An eval is better only when its lowest " +
			"per-trial rate is above the other's highest. Otherwise they tie. The rate is the share of eval jobs that " +
			"passed their held-out tests, when both evals ran held-out tests for the same jobs. Else it is the share that " +
			"the merge gate would allow. Each verdict says which.\n\n" +
			"LABEL names an eval's column, such as router=9c1e0d…. With --wait the command first waits until no eval job " +
			"of any of them is queued or running.",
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
			if _, err := lookAtEvals(cmd.Context(), options, server, names, waitAll); err != nil {
				return err
			}
			client, err := dialEvals(cmd.Context(), options, server)
			if err != nil {
				return err
			}
			response, err := client.CompareEvals(cmd.Context(), connect.NewRequest(&tsunev1.CompareEvalsRequest{Evals: names}))
			if err != nil {
				return err
			}
			compared := response.Msg
			if len(compared.JobIds) == 0 {
				return wrongUse(errors.New("no job was replayed by every eval named, so there is nothing to compare"))
			}
			return printAnswer(options.stdout, compareJSON, compared, func(out io.Writer) { printEvalComparison(out, compared, columns) })
		},
	}
	compare.Flags().BoolVar(&waitAll, "wait", false, "wait until no eval job of any eval named is queued or running")
	addJSONFlag(compare, &compareJSON)

	command.AddCommand(start, report, compare)
	server.add(command, "operator API token")
	return command
}

// Each look dials again, because a server that restarts can have another address. A first look that
// fails ends the wait, since that is more often a wrong URL than a busy server.
func lookAtEvals(ctx context.Context, options *commandOptions, server serverFlags, names []string, wait bool) ([]*tsunev1.GetEvalResponse, error) {
	var answered time.Time
	for {
		reports, err := readEvals(ctx, options, server, names)
		kind, canWork := canWorkLater(err)
		switch {
		case err == nil:
			answered = time.Now()
			if !wait || !slices.ContainsFunc(reports, evalGoing) {
				return reports, nil
			}
		case !wait || answered.IsZero() || ctx.Err() != nil || !canWork:
			return nil, err
		case time.Since(answered) >= evalPatience:
			return nil, &failure{kind: kind, err: fmt.Errorf("no report for %s: %w", evalPatience, err), fromServer: kind == unavailable}
		default:
			fmt.Fprintf(options.stderr, "tsune: the control plane did not answer, so asking again in %s: %s\n", evalPollInterval, errorText(err))
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(evalPollInterval):
		}
	}
}

func readEvals(ctx context.Context, options *commandOptions, server serverFlags, names []string) ([]*tsunev1.GetEvalResponse, error) {
	client, err := dialEvals(ctx, options, server)
	if err != nil {
		return nil, err
	}
	reports := make([]*tsunev1.GetEvalResponse, 0, len(names))
	for _, name := range names {
		response, err := client.GetEval(ctx, connect.NewRequest(&tsunev1.GetEvalRequest{Eval: name}))
		if err != nil {
			return nil, err
		}
		reports = append(reports, response.Msg)
	}
	return reports, nil
}

func dialEvals(ctx context.Context, options *commandOptions, server serverFlags) (tsunev1connect.EvalServiceClient, error) {
	plane, err := dialControlPlane(ctx, options, server, anyRevision)
	if err != nil {
		return nil, err
	}
	return newClient(plane, operatorCallTimeout, tsunev1connect.NewEvalServiceClient), nil
}

func loadCandidate(options *commandOptions, directory string, folderOnly bool) (string, *factory.Factory, error) {
	folder := factory.Folder{Path: directory, NamedBy: "--factory"}
	if directory == "" {
		cfg, err := loadConfig(options)
		if err != nil {
			return "", nil, err
		}
		folder = cfg.Server.FactoryFolder()
	}
	builtIn := factory.Shipped()
	if folderOnly {
		builtIn = embed.FS{}
	}
	loaded, err := factory.LoadOver(builtIn, folder)
	if err != nil {
		return "", nil, wrongUse(fmt.Errorf("the candidate factory in %s: %w", folder.Path, err))
	}
	return folder.Path, loaded, nil
}

type evalCandidate struct {
	Folder     string `json:"folder"`
	Pipelines  int    `json:"pipelines"`
	Agents     int    `json:"agents"`
	SkillFiles int    `json:"skillFiles"`
}

func countCandidate(directory string, candidate *factory.Factory) evalCandidate {
	holds := evalCandidate{Folder: directory, Pipelines: len(candidate.Pipelines), Agents: len(candidate.Agents)}
	for path := range candidate.Sources {
		if strings.HasPrefix(path, "skills/") {
			holds.SkillFiles++
		}
	}
	return holds
}

func printCandidate(out io.Writer, holds evalCandidate) {
	fmt.Fprintf(out, "The candidate factory in %s loads: %s, %s and %s. Started nothing.\n", termtext.OneLine(holds.Folder),
		evalCount(holds.Pipelines, "pipeline", "pipelines"), evalCount(holds.Agents, "agent", "agents"),
		evalCount(holds.SkillFiles, "file in skills/", "files in skills/"))
}

func printEvalStarted(out io.Writer, started *tsunev1.StartEvalResponse, configFlag string) {
	fmt.Fprintf(out, "Started eval %s with %s:\n", termtext.OneLine(started.Eval), evalCount(len(started.Jobs), "eval job", "eval jobs"))
	for _, pair := range started.Jobs {
		fmt.Fprintf(out, "  %s → %s, trial %d\n", termtext.OneLine(pair.OriginalJobId), termtext.OneLine(pair.EvalJobId), pair.Trial)
	}
	fmt.Fprintf(out, "Compare them with: tsune eval report --wait%s %s\n", configFlag, termtext.OneLine(started.Eval))
}

func evalGoing(report *tsunev1.GetEvalResponse) bool {
	for _, row := range report.Rows {
		switch row.Eval.GetState() {
		case tsunev1.JobState_JOB_STATE_QUEUED, tsunev1.JobState_JOB_STATE_RUNNING:
			return true
		}
	}
	return false
}

func printEvalReport(out io.Writer, report *tsunev1.GetEvalResponse) {
	eval := report.GetEval()
	fmt.Fprintf(out, "Eval %s: %s, %d ended\n\n", termtext.OneLine(eval.GetName()), evalCount(int(eval.GetJobs()), "eval job", "eval jobs"), eval.GetEnded())
	table := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "JOB\tTRIAL\tEVAL JOB\tOUTCOME\tTOKENS\tCOST\tDIFF\tHELD-OUT TESTS")
	for _, row := range report.Rows {
		original, replay := cmp.Or(row.Original, &tsunev1.EvalOutcome{}), cmp.Or(row.Eval, &tsunev1.EvalOutcome{})
		fmt.Fprintf(table, "%s\t%d\t%s\t%s\t%s\t%s\t%s\t%s\n", termtext.OneLine(original.GetJobId()), row.Trial, termtext.OneLine(replay.GetJobId()),
			evalCompared(evalState(original), evalState(replay)),
			evalCompared(fmt.Sprint(original.GetTokens()), fmt.Sprint(replay.GetTokens())),
			evalCompared(evalDollars(original.Cost), evalDollars(replay.Cost)),
			evalCompared(evalDiff(original.GetChange()), evalDiff(replay.GetChange())),
			evalHoldout(replay))
	}
	_ = table.Flush()

	live, candidate := cmp.Or(eval.GetLive(), &tsunev1.EvalTotals{}), cmp.Or(eval.GetCandidate(), &tsunev1.EvalTotals{})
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

func evalHoldout(outcome *tsunev1.EvalOutcome) string {
	if outcome.GetHoldout() == tsunev1.EvalHoldout_EVAL_HOLDOUT_UNSPECIFIED {
		return "-"
	}
	return jobwords.Enum(outcome.GetHoldout(), "EVAL_HOLDOUT_")
}

func evalCompared(before, after string) string { return before + " → " + after }

func evalOutOf(count, jobs int32) string { return fmt.Sprintf("%d/%d", count, jobs) }

func evalState(outcome *tsunev1.EvalOutcome) string {
	if outcome.GetState() == tsunev1.JobState_JOB_STATE_UNSPECIFIED {
		return "deleted"
	}
	return jobwords.State(outcome.GetState())
}

func evalDollars(cost *float64) string {
	if cost == nil {
		return "-"
	}
	return fmt.Sprintf("$%.2f", *cost)
}

func evalDuration(length *durationpb.Duration) string {
	if length == nil {
		return "-"
	}
	return length.AsDuration().Round(time.Second).String()
}

func evalDiff(change *tsunev1.EvalChange) string {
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
