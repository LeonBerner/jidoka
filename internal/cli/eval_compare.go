package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
)

// evalColumn is an eval jidoka eval compare names, and the label of its column.
type evalColumn struct{ label, name string }

// parseEvalColumns reads each argument as an eval's name, or as LABEL=NAME.
// An eval with no label is labelled with the start of its name.
func parseEvalColumns(args []string) ([]evalColumn, error) {
	columns := make([]evalColumn, 0, len(args))
	for _, arg := range args {
		label, name, labelled := strings.Cut(arg, "=")
		if !labelled {
			label, name = shortEvalName(arg), arg
		}
		label, name = strings.TrimSpace(label), strings.TrimSpace(name)
		if label == "" || name == "" {
			return nil, fmt.Errorf("%q names no eval: give EVAL or LABEL=EVAL", arg)
		}
		if slices.ContainsFunc(columns, func(column evalColumn) bool { return column.label == label }) {
			return nil, fmt.Errorf("two evals are labelled %q", label)
		}
		columns = append(columns, evalColumn{label: label, name: name})
	}
	return columns, nil
}

// shortEvalName is the start of an eval's name, which tells evals apart.
func shortEvalName(name string) string { return name[:min(len(name), 12)] }

// printEvalComparison prints one column for each eval, then the control
// plane's verdict on each pair, with each side's range of merge gate allows
// and its cost per allowed job beside it.
func printEvalComparison(out io.Writer, compared *jidokav1.CompareEvalsResponse, columns []evalColumn) {
	labels := map[string]string{}
	for _, column := range columns {
		labels[column.name] = column.label
	}
	fmt.Fprintf(out, "Over the %s every eval replayed:\n\n", evalCount(len(compared.JobIds), "job", "jobs"))
	table := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	row := func(measure string, cell func(*jidokav1.EvalSummary) string) {
		cells := []string{measure}
		for _, summary := range compared.Evals {
			cells = append(cells, cell(summary))
		}
		fmt.Fprintln(table, strings.Join(cells, "\t"))
	}
	row("", func(summary *jidokav1.EvalSummary) string { return labels[summary.Name] })
	row("Eval", func(summary *jidokav1.EvalSummary) string { return shortEvalName(summary.Name) })
	row("Eval jobs ended", func(summary *jidokav1.EvalSummary) string {
		var ended, jobs int32
		for _, trial := range summary.Trials {
			ended, jobs = ended+trial.Ended, jobs+trial.Jobs
		}
		return evalOutOf(ended, jobs)
	})
	row("Merge gate allows, per trial", func(summary *jidokav1.EvalSummary) string {
		return perTrial(summary, func(trial *jidokav1.EvalTrial) int32 { return trial.MergeGateAllows })
	})
	row("Succeeded, per trial", func(summary *jidokav1.EvalSummary) string {
		return perTrial(summary, func(trial *jidokav1.EvalTrial) int32 { return trial.Succeeded })
	})
	row("Held-out tests passed, per trial", func(summary *jidokav1.EvalSummary) string {
		cells := make([]string, 0, len(summary.Trials))
		for _, trial := range summary.Trials {
			cells = append(cells, heldOutOf(trial.HoldoutPassed, trial.HoldoutCounted))
		}
		return strings.Join(cells, " ")
	})
	row("Spend per job", func(summary *jidokav1.EvalSummary) string { return evalDollars(summary.SpendPerJob) })
	row("Cost per allowed job", func(summary *jidokav1.EvalSummary) string { return evalDollars(summary.CostPerAllowedJob) })
	row("Median run time", func(summary *jidokav1.EvalSummary) string { return evalDuration(summary.MedianRunTime) })
	_ = table.Flush()

	summaries := map[string]*jidokav1.EvalSummary{}
	for _, summary := range compared.Evals {
		summaries[summary.Name] = summary
	}
	fmt.Fprintln(out)
	for _, verdict := range compared.Verdicts {
		a, b := summaries[verdict.A], summaries[verdict.B]
		judged := "they tie"
		if verdict.Better != "" {
			judged = labels[verdict.Better] + " is better"
		}
		measures := ""
		if verdict.JudgedBy == jidokav1.EvalJudgedBy_EVAL_JUDGED_BY_HOLDOUT {
			judged += " on held-out tests"
			measures = fmt.Sprintf("Held-out tests pass a trial %s against %s; merge gate allows", holdoutRange(a), holdoutRange(b))
		} else {
			judged += " on the merge gate"
			measures = "Merge gate allows"
		}
		fmt.Fprintf(out, "%s vs %s: %s. %s a trial %s against %s; cost per allowed job %s against %s.\n",
			labels[verdict.A], labels[verdict.B], judged, measures, allowRange(a), allowRange(b),
			evalDollars(a.CostPerAllowedJob), evalDollars(b.CostPerAllowedJob))
	}
}

// heldOutOf is how many eval jobs passed the held-out tests out of those
// counted, or - when none was.
func heldOutOf(passed, counted int32) string {
	if counted == 0 {
		return "-"
	}
	return evalOutOf(passed, counted)
}

// perTrial is a count of each trial's eval jobs that ended, as a fraction of
// them, or - for a trial with none ended.
func perTrial(summary *jidokav1.EvalSummary, count func(*jidokav1.EvalTrial) int32) string {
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

// allowRange is the lowest and highest share of a trial's eval jobs that ended
// that the merge gate would allow, as percentages, or - with none ended.
func allowRange(summary *jidokav1.EvalSummary) string {
	return shareRange(summary, func(trial *jidokav1.EvalTrial) (int32, int32) { return trial.MergeGateAllows, trial.Ended })
}

// holdoutRange is the lowest and highest share of a trial's eval jobs counted
// that passed the held-out tests, as percentages, or - with none counted.
func holdoutRange(summary *jidokav1.EvalSummary) string {
	return shareRange(summary, func(trial *jidokav1.EvalTrial) (int32, int32) { return trial.HoldoutPassed, trial.HoldoutCounted })
}

// shareRange is the lowest and highest share of the trials that have eval jobs
// to share, as percentages, or - with none.
func shareRange(summary *jidokav1.EvalSummary, share func(*jidokav1.EvalTrial) (count, of int32)) string {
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
