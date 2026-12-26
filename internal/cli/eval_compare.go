package cli

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"

	"github.com/LeonBerner/tsune/internal/platform/termtext"
)

type evalColumn struct{ label, name string }

func parseEvalColumns(args []string) ([]evalColumn, error) {
	columns := make([]evalColumn, 0, len(args))
	for _, arg := range args {
		label, name, labelled := strings.Cut(arg, "=")
		if !labelled {
			label, name = shortEvalName(arg), arg
		}
		label, name = strings.TrimSpace(label), strings.TrimSpace(name)
		if label == "" || name == "" {
			return nil, wrongUse(fmt.Errorf("%q names no eval: give EVAL or LABEL=EVAL", arg))
		}
		if slices.ContainsFunc(columns, func(column evalColumn) bool { return column.label == label }) {
			return nil, wrongUse(fmt.Errorf("two evals are labelled %q", label))
		}
		columns = append(columns, evalColumn{label: label, name: name})
	}
	return columns, nil
}

func shortEvalName(name string) string { return name[:min(len(name), 12)] }

func printEvalComparison(out io.Writer, compared *tsunev1.CompareEvalsResponse, columns []evalColumn) {
	labels := map[string]string{}
	for _, column := range columns {
		labels[column.name] = column.label
	}
	label := func(name string) string { return termtext.OneLine(cmp.Or(labels[name], shortEvalName(name))) }
	fmt.Fprintf(out, "Over the %s every eval replayed:\n\n", evalCount(len(compared.JobIds), "job", "jobs"))
	table := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	row := func(measure string, cell func(*tsunev1.EvalSummary) string) {
		cells := []string{measure}
		for _, summary := range compared.Evals {
			cells = append(cells, cell(summary))
		}
		fmt.Fprintln(table, strings.Join(cells, "\t"))
	}
	row("", func(summary *tsunev1.EvalSummary) string { return label(summary.Name) })
	row("Eval", func(summary *tsunev1.EvalSummary) string { return termtext.OneLine(shortEvalName(summary.Name)) })
	row("Eval jobs ended", func(summary *tsunev1.EvalSummary) string {
		var ended, jobs int32
		for _, trial := range summary.Trials {
			ended, jobs = ended+trial.Ended, jobs+trial.Jobs
		}
		return evalOutOf(ended, jobs)
	})
	row("Merge gate allows, per trial", func(summary *tsunev1.EvalSummary) string {
		return perTrial(summary, func(trial *tsunev1.EvalTrial) int32 { return trial.MergeGateAllows })
	})
	row("Succeeded, per trial", func(summary *tsunev1.EvalSummary) string {
		return perTrial(summary, func(trial *tsunev1.EvalTrial) int32 { return trial.Succeeded })
	})
	row("Held-out tests passed, per trial", func(summary *tsunev1.EvalSummary) string {
		cells := make([]string, 0, len(summary.Trials))
		for _, trial := range summary.Trials {
			cells = append(cells, heldOutOf(trial.HoldoutPassed, trial.HoldoutCounted))
		}
		return strings.Join(cells, " ")
	})
	row("Spend per job", func(summary *tsunev1.EvalSummary) string { return evalDollars(summary.SpendPerJob) })
	row("Cost per allowed job", func(summary *tsunev1.EvalSummary) string { return evalDollars(summary.CostPerAllowedJob) })
	row("Median run time", func(summary *tsunev1.EvalSummary) string { return evalDuration(summary.MedianRunTime) })
	_ = table.Flush()

	summaries := map[string]*tsunev1.EvalSummary{}
	for _, summary := range compared.Evals {
		summaries[summary.Name] = summary
	}
	fmt.Fprintln(out)
	for _, verdict := range compared.Verdicts {
		a, b := cmp.Or(summaries[verdict.A], &tsunev1.EvalSummary{}), cmp.Or(summaries[verdict.B], &tsunev1.EvalSummary{})
		judged := "they tie"
		if verdict.Better != "" {
			judged = label(verdict.Better) + " is better"
		}
		measures := ""
		if verdict.JudgedBy == tsunev1.EvalJudgedBy_EVAL_JUDGED_BY_HOLDOUT {
			judged += " on held-out tests"
			measures = fmt.Sprintf("Held-out tests pass a trial %s against %s; merge gate allows", holdoutRange(a), holdoutRange(b))
		} else {
			judged += " on the merge gate"
			measures = "Merge gate allows"
		}
		fmt.Fprintf(out, "%s vs %s: %s. %s a trial %s against %s; cost per allowed job %s against %s.\n",
			label(verdict.A), label(verdict.B), judged, measures, allowRange(a), allowRange(b),
			evalDollars(a.CostPerAllowedJob), evalDollars(b.CostPerAllowedJob))
	}
}

func heldOutOf(passed, counted int32) string {
	if counted == 0 {
		return "-"
	}
	return evalOutOf(passed, counted)
}

func perTrial(summary *tsunev1.EvalSummary, count func(*tsunev1.EvalTrial) int32) string {
	cells := make([]string, 0, len(summary.Trials))
	for _, trial := range summary.Trials {
		if trial.Ended == 0 {
			cells = append(cells, "-")
			continue
		}
		cells = append(cells, evalOutOf(count(trial), trial.Ended))
	}
	return strings.Join(cells, " ")
}

func allowRange(summary *tsunev1.EvalSummary) string {
	return shareRange(summary, func(trial *tsunev1.EvalTrial) (int32, int32) { return trial.MergeGateAllows, trial.Ended })
}

func holdoutRange(summary *tsunev1.EvalSummary) string {
	return shareRange(summary, func(trial *tsunev1.EvalTrial) (int32, int32) { return trial.HoldoutPassed, trial.HoldoutCounted })
}

func shareRange(summary *tsunev1.EvalSummary, share func(*tsunev1.EvalTrial) (count, of int32)) string {
	var shares []float64
	for _, trial := range summary.Trials {
		if count, of := share(trial); of > 0 {
			shares = append(shares, 100*float64(count)/float64(of))
		}
	}
	if len(shares) == 0 {
		return "-"
	}
	low, high := fmt.Sprintf("%.0f%%", slices.Min(shares)), fmt.Sprintf("%.0f%%", slices.Max(shares))
	if low == high {
		return low
	}
	return low + "–" + high
}
