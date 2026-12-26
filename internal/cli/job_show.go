package cli

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/jobs/record"
)

const (
	maxShownRuns   = 5
	labelWidth     = 14
	minWrappedText = 10
)

func newJobShowCommand(options *commandOptions) *cobra.Command {
	var server serverFlags
	var asJSON bool
	command := &cobra.Command{
		Use:   "show <job>",
		Short: "Show one job, and what you can do next",
		Long:  "Show how a job stands, what it waits for or why it failed, its last runs, and what you can do next. " + jobNameHelp,
		Args:  oneJob,
		RunE: func(command *cobra.Command, args []string) error {
			found, err := findJob(command.Context(), options, server, args[0])
			if err != nil {
				return err
			}
			return printAnswer(options.stdout, asJSON, found.page, func(out io.Writer) {
				printJobPage(jobSheet{out: out, terminal: terminalColumns(options.stdout, usualColumns)}, found)
			})
		},
	}
	addJSONFlag(command, &asJSON)
	server.add(command, "API token that can read")
	return command
}

// jobSheet starts no line with text of a job, because that text could look like a line of Tsune.
type jobSheet struct {
	out      io.Writer
	terminal int
}

func (s jobSheet) lines(label, mark, text string) {
	for i, line := range s.wrap(text, labelWidth+len(mark)) {
		if i > 0 {
			label = ""
		}
		fmt.Fprintln(s.out, strings.TrimRight(fmt.Sprintf("%-*s%s%s", labelWidth, label, mark, line), " "))
	}
}

func (s jobSheet) wrap(text string, taken int) []string {
	if s.terminal == 0 {
		return []string{oneLine(text)}
	}
	return wrapped(oneLine(text), max(s.terminal-taken, minWrappedText))
}

func (s jobSheet) row(label, text string) {
	if text != "" {
		s.lines(label, "", text)
	}
}

// exact is for a URL or a command, which a person copies.
func (s jobSheet) exact(label, text string) {
	fmt.Fprintf(s.out, "%-*s%s\n", labelWidth, label, oneLine(text))
}

func (s jobSheet) quote(label, text string) {
	for line := range strings.SplitSeq(text, "\n") {
		s.lines(label, "| ", line)
		label = ""
	}
}

// said puts one line of text beside its label and who said it, and quotes more lines.
func (s jobSheet) said(label, who, text string) {
	text = strings.TrimRight(strings.TrimLeft(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n ")
	quoted := strings.Contains(text, "\n")
	switch {
	case who == "" && quoted:
		s.quote(label, text)
	case who == "" || text == "":
		s.row(label, who+text)
	case quoted:
		s.row(label, who+":")
		s.quote("", text)
	default:
		s.row(label, who+": "+text)
	}
}

func printJobPage(sheet jobSheet, found foundJob) {
	page := found.page
	job := page.GetJob()
	sheet.row("Title", job.GetTitle())
	sheet.exact("Job", found.id)
	state, group := stateWord(job.GetState()), groupWord(job.GetGroup())
	if state != group {
		state += " (" + group + ")"
	}
	sheet.row("State", state)
	printGate(sheet, job)
	if job.GetState() == tsunev1.JobState_JOB_STATE_FAILED {
		printFailure(sheet, page)
	}
	for _, reason := range page.GetWait().GetReasons() {
		sheet.row("Waits", waitReason(reason))
	}
	if at := page.GetWait().GetFailsAt(); at != nil {
		sheet.row("Fails at", shownTime(at)+", if no runner takes it before")
	}
	printPullRequest(sheet, page)
	sheet.row("Repository", job.GetRepository())
	sheet.row("Pipeline", job.GetPipeline())
	started := shownTime(job.GetCreatedAt())
	if job.GetCreatedBy() != "" {
		started += " by " + job.GetCreatedBy()
	}
	if job.GetSource() != "" {
		started += ", from " + job.GetSource()
	}
	sheet.row("Started", started)
	if figures := page.GetFigures(); figures != nil && figures.CostUsd != nil {
		sheet.row("Cost", fmt.Sprintf("$%.2f", figures.GetCostUsd()))
	}
	printRuns(sheet, page.GetRuns())
	fmt.Fprintln(sheet.out)
	sheet.row("Next", nextAction(job))
	if job.GetState() == tsunev1.JobState_JOB_STATE_FAILED {
		sheet.exact("Run again", "tsune job rerun "+found.id+found.flags)
	}
	sheet.exact("Web app", found.plane.shown()+"/#/jobs/"+found.id)
	if len(page.GetRuns()) > 0 {
		sheet.exact("Output", "tsune job log "+found.id+found.flags)
	}
}

func waitsAtGate(job *tsunev1.Job) bool {
	return job.GetState() == tsunev1.JobState_JOB_STATE_WAITING && job.GetGate() != nil && job.GetGate().GetDecision() == tsunev1.GateDecision_GATE_DECISION_UNSPECIFIED
}

func printGate(sheet jobSheet, job *tsunev1.Job) {
	gate := job.GetGate()
	switch {
	case waitsAtGate(job):
		sheet.said("Gate", gate.GetStep(), gate.GetMessage())
		if gate.GetDetails() != "" {
			sheet.quote("", strings.TrimRight(gate.GetDetails(), "\r\n "))
		}
		if gate.GetTimeoutAt() != nil {
			sheet.row("Times out", shownTime(gate.GetTimeoutAt()))
		}
		printTriggers(sheet, gate.GetTriggers())
	case gate.GetDecision() != tsunev1.GateDecision_GATE_DECISION_UNSPECIFIED:
		decided := gate.GetStep() + " " + strings.ReplaceAll(enumWord(gate.GetDecision(), "GATE_DECISION_"), "_", " ")
		if gate.GetDecidedBy() != "" {
			decided += " by " + gate.GetDecidedBy()
		}
		sheet.said("Gate", decided, gate.GetReason())
	}
}

func printTriggers(sheet jobSheet, triggers []*tsunev1.GateTrigger) {
	for _, trigger := range triggers {
		starts := "after an approval, step " + trigger.GetStep()
		switch {
		case trigger.GetMissing():
			sheet.row("Starts", starts+" starts the jobs of "+trigger.GetFrom()+", but no step wrote this file yet")
		case trigger.GetInvalid() != "":
			sheet.row("Starts", starts+" starts the jobs of "+trigger.GetFrom()+", but this file is not valid now: "+trigger.GetInvalid())
		default:
			count := "1 job"
			if len(trigger.GetJobs()) != 1 {
				count = fmt.Sprintf("%d jobs", len(trigger.GetJobs()))
			}
			if len(trigger.GetJobs()) > 0 {
				count += ". --json shows the whole request of each job"
			}
			sheet.row("Starts", starts+" starts "+count)
			printPlannedJobs(sheet, "", "| ", trigger.GetJobs())
		}
	}
}

func printPlannedJobs(sheet jobSheet, when, mark string, planned []*tsunev1.PlannedJob) {
	for _, job := range planned {
		request, _, _ := strings.Cut(strings.TrimSpace(job.GetPrompt()), "\n")
		text := when + job.GetRepo() + ": " + cmp.Or(job.GetTitle(), request)
		if job.GetPipeline() != "" {
			text += " (" + job.GetPipeline() + ")"
		}
		sheet.lines("", mark, text)
		printPlannedJobs(sheet, "then, when its pull request opens, ", mark+"  ", job.GetOnPr())
		printPlannedJobs(sheet, "then, when it merges, ", mark+"  ", job.GetOnMerge())
	}
}

func printFailure(sheet jobSheet, page *tsunev1.GetJobResponse) {
	job := page.GetJob()
	if over := job.GetOverBudget(); over != nil {
		where := ""
		if over.GetStep() != "" {
			where = " at step " + over.GetStep()
		}
		sheet.row("Over budget", fmt.Sprintf("spent %g of %g %s of the %s budget%s", over.GetSpent(), over.GetLimit(), over.GetUnit(), over.GetScope(), where))
	}
	if held := job.GetHeldPush(); held != nil {
		sheet.said("Held push", "step "+held.GetStep(), strings.Join(held.GetFindings(), "\n"))
	}
	where, why := failureOf(page)
	if where != "" {
		where = "step " + where
	}
	sheet.said("Failed", where, why)
}

func failureOf(page *tsunev1.GetJobResponse) (step, why string) {
	if runs := page.GetRuns(); len(runs) > 0 {
		last := runs[len(runs)-1]
		step = cmp.Or(last.GetFailedStep(), last.GetReport().GetFailedStep())
		for _, result := range last.GetSteps() {
			if result.GetName() == step {
				why = result.GetError()
			}
		}
		why = cmp.Or(why, last.GetReport().GetSummary())
	}
	if why != "" {
		return step, why
	}
	for _, entry := range slices.Backward(page.GetHistory()) {
		if entry.GetKind() == tsunev1.HistoryKind_HISTORY_KIND_MESSAGE {
			return step, entry.GetBody()
		}
	}
	return step, ""
}

func waitReason(reason *tsunev1.WaitReason) string {
	switch {
	case reason.GetNoRunnerOnline() != nil:
		return "No runner is online. Start a runner, or check that yours can reach the control plane"
	case reason.GetRunnerLacks() != nil:
		lacks := reason.GetRunnerLacks()
		var needs []string
		for _, harness := range lacks.GetHarnesses() {
			needs = append(needs, "the harness "+harness)
		}
		for _, label := range lacks.GetLabels() {
			needs = append(needs, "the label "+label)
		}
		if lacks.GetIsolation() != tsunev1.Isolation_ISOLATION_UNSPECIFIED {
			needs = append(needs, "the isolation "+enumWord(lacks.GetIsolation(), "ISOLATION_"))
		}
		return "No online runner has all that it needs: " + strings.Join(needs, ", ")
	case reason.GetProjectCap() != nil:
		capped := reason.GetProjectCap()
		return fmt.Sprintf("%s is at its project cap: its jobs hold %d of %d places", capped.GetRepository(), capped.GetHeld(), capped.GetCap())
	case reason.GetRunnersBusy() != nil:
		return "Each runner that can take it is busy: " + strings.Join(reason.GetRunnersBusy().GetRunners(), ", ")
	case reason.GetRetryBackoff() != nil:
		return "It runs again at " + shownTime(reason.GetRetryBackoff().GetRetryAt())
	case reason.GetCandidateUnread() != nil:
		return "Tsune could not read the candidate factory of this eval yet"
	case reason.GetUsageLimit() != nil:
		limit := reason.GetUsageLimit()
		return fmt.Sprintf("The usage limit of %s resets at %s", cmp.Or(limit.GetHarness(), "a harness"), shownTime(limit.GetRetryAt()))
	}
	return "For a reason that this program does not know"
}

func printPullRequest(sheet jobSheet, page *tsunev1.GetJobResponse) {
	pull := page.GetJob().GetPullRequest()
	if pull == nil {
		return
	}
	var stands []string
	if pull.GetMergedBy() != "" {
		stands = append(stands, "merged by "+pull.GetMergedBy())
	} else if pull.GetState() != tsunev1.PullRequestState_PULL_REQUEST_STATE_UNSPECIFIED {
		stands = append(stands, enumWord(pull.GetState(), "PULL_REQUEST_STATE_"))
	}
	if pull.GetWaitsForChecks() {
		stands = append(stands, "waits for its checks")
	}
	shown := cmp.Or(pull.GetUrl(), fmt.Sprintf("#%d", pull.GetNumber()))
	if len(stands) > 0 {
		shown += " (" + strings.Join(stands, ", ") + ")"
	}
	sheet.exact("Pull request", shown)
	sheet.said("On hold", "", page.GetHold())
}

func printRuns(sheet jobSheet, runs []*tsunev1.Run) {
	if len(runs) == 0 {
		return
	}
	const indent, runnerColumn = "  ", "RUNNER"
	shown := slices.Clone(runs)
	slices.Reverse(shown)
	shown = shown[:min(len(shown), maxShownRuns)]
	columns := []tableColumn{{name: "ID"}, {name: "STATE"}, {name: runnerColumn}, {name: "STARTED"}}
	for _, run := range shown {
		for i, cell := range []string{run.GetId(), enumWord(run.GetState(), "RUN_STATE_"), run.GetRunner(), shownTime(run.GetStartedAt())} {
			columns[i].cells = append(columns[i].cells, cmp.Or(oneLine(cell), "-"))
		}
	}
	lines := table{columns: columns, cut: runnerColumn, atLeast: len(runnerColumn), leftOut: []string{"STARTED", runnerColumn}, terminal: max(sheet.terminal-len(indent), 0)}.lines()
	fmt.Fprintln(sheet.out, "\nRuns, newest first")
	for i, run := range shown {
		fmt.Fprintln(sheet.out, indent+lines[i])
		if run.GetFailedStep() == "" {
			continue
		}
		for _, line := range sheet.wrap("failed at step "+run.GetFailedStep(), 2*len(indent)) {
			fmt.Fprintln(sheet.out, indent+indent+line)
		}
	}
	if more := len(runs) - len(shown); more > 0 {
		fmt.Fprintf(sheet.out, "%sand %d more, which --json shows\n", indent, more)
	}
}

func nextAction(job *tsunev1.Job) string {
	switch {
	case waitsAtGate(job) && job.GetGate().GetSendBackTo() != "":
		return "Approve the gate, deny it or send the job back, in the web app"
	case waitsAtGate(job):
		return "Approve or deny the gate in the web app"
	case job.GetHeldPush() != nil:
		return "Read what the push guard found. Then allow the push in the web app, or run the job again"
	case job.GetState() == tsunev1.JobState_JOB_STATE_FAILED:
		return "Read the output. Then run the job again"
	case job.GetGroup() == tsunev1.JobGroup_JOB_GROUP_NEEDS_PERSON && job.GetPullRequest() != nil && job.GetSource() != record.OriginEval:
		return "Review the pull request, and merge it"
	}
	return ""
}
