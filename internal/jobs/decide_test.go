package jobs

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"

	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runs"
)

var update = flag.Bool("update", false, "rewrite testdata/decide.golden from Decide")

var (
	t0  = time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	now = t0.Add(2 * time.Hour)
)

func at(t time.Time) *time.Time { return &t }

func millis(n int64) *int64 { return &n }

// jobIn is the job each row starts from: one per state, plus an automation's
// working job, since automations never wait for a person.
var jobIn = []struct {
	name string
	job  Job
}{
	{"working", Job{State: Working, UpdatedAt: t0}},
	{"working (automation)", Job{State: Working, Automation: true, UpdatedAt: t0}},
	// A job whose runner was lost, or whose run failed, as often as retrying allows. Its first
	// run took one of its project's places.
	{"working (retries used up)", Job{
		State: Working, Retried: Retries{RunnerLost: 2, RunFailed: 2}, RetryAt: at(t0.Add(time.Hour)), HoldsPlace: true, UpdatedAt: t0,
	}},
	{"waiting", Job{
		State:                  Waiting,
		Gate:                   &Gate{Step: "approve", Message: "Check the plan.", WaitingSince: at(t0), TimeoutAt: at(t0.Add(time.Hour))},
		RemainingTimeoutMillis: millis(600_000),
		ResumeCheckpointRun:    "",
		HoldsPlace:             true,
		UpdatedAt:              t0,
	}},
	{"pr_ready", Job{
		State: PRReady, PRNumber: 7, PRState: PROpen, PRStateAt: at(t0), PROpenedAt: at(t0),
		Shipping: "watch-1", MergeGateDecision: "approve", MergeGateRisk: "low", MergeGateReason: "small",
		Retried:   Retries{ChecksFailed: 1},
		UpdatedAt: t0,
	}},
	{"done", Job{State: Done, PRNumber: 7, PRState: PRMerged, PRStateAt: at(t0), PROpenedAt: at(t0), MergedAt: at(t0), UpdatedAt: t0}},
	{"failed", Job{State: Failed, PRNumber: 7, PRState: PROpen, PRStateAt: at(t0), PROpenedAt: at(t0), UpdatedAt: t0}},
	{"cancelled", Job{State: Cancelled, PRNumber: 7, PRState: PROpen, PRStateAt: at(t0), PROpenedAt: at(t0), UpdatedAt: t0}},
	// A traced job owes spans (ADR 0011). The rows above, which have no trace ID, owe none.
	{"working (traced)", Job{State: Working, TraceID: traceID, UpdatedAt: t0}},
	{"pr_ready (traced)", Job{
		State: PRReady, TraceID: traceID, PRNumber: 7, PRState: PROpen, PRStateAt: at(t0), PROpenedAt: at(t0), Shipping: "watch-1", UpdatedAt: t0,
	}},
	{"failed (traced)", Job{State: Failed, TraceID: traceID, PRNumber: 7, PRState: PROpen, PRStateAt: at(t0), PROpenedAt: at(t0), UpdatedAt: t0}},
}

const traceID = "0102030405060708090a0b0c0d0e0f10"

// policies are the retry policies every run in the table ends with: two retries
// after a lost runner and two after a failed run. A run that succeeded or was
// refused never retries.
var policies = RetryPolicies{
	RunnerLost: {Retries: 2, Backoff: 10 * time.Second},
	RunFailed:  {Retries: 2, Backoff: time.Minute},
}

func succeeded(outcome, summary string) RunEnded {
	return RunEnded{Run: "run_2", Status: runs.Succeeded, Report: &runnerv1.Report{Outcome: outcome, Summary: summary}, Retry: policies}
}

func with(e RunEnded, change func(*RunEnded)) RunEnded {
	change(&e)
	return e
}

var openPR = &PR{Number: 7, OpenedAt: t0}

// events lists every event Decide takes, with the variants that lead to
// different rows. Each builds its event for the job it is given, so events
// that name the job's generation name the one it is in.
var events = []struct {
	name  string
	event func(Job) Event
}{
	{"run started", func(Job) Event { return RunStarted{Run: "run_1"} }},
	{"run ended: runner lost", func(Job) Event { return RunEnded{Run: "run_2", Status: runs.Interrupted, Retry: policies} }},
	{"run ended: waiting at a gate with a timeout", func(Job) Event {
		return RunEnded{Run: "run_2", Status: runs.Waiting, Gate: &Pause{Step: "approve", Message: "Check the plan.", Details: "plan.md", Timeout: time.Hour}, Budget: millis(300_000)}
	}},
	{"run ended: waiting at a gate without a timeout", func(Job) Event {
		return RunEnded{Run: "run_2", Status: runs.Waiting, Gate: &Pause{Step: "approve"}}
	}},
	{"run ended: pull request ready and open", func(Job) Event {
		return with(succeeded(runnerv1.OutcomePRReady, "Opened a fix."), func(e *RunEnded) {
			e.PR, e.PRLink = openPR, "https://forge.test/pr/7"
			e.Handover = &Handover{Watch: "watch-2", MergeGate: &MergeGate{Decision: "approve", Risk: "low", Reason: "small"}}
		})
	}},
	{"run ended: pull request ready and open, input waiting", func(Job) Event {
		return with(succeeded(runnerv1.OutcomePRReady, "Opened a fix."), func(e *RunEnded) {
			e.PR, e.UnreadInput = openPR, true
			e.Handover = &Handover{Watch: "watch-2", MergeGate: &MergeGate{Decision: "approve"}}
		})
	}},
	{"run ended: pull request for the merge gate run", func(Job) Event {
		return with(succeeded(runnerv1.OutcomePRReady, "Opened a fix."), func(e *RunEnded) {
			e.PR, e.PRLink, e.MergeGateHead = openPR, "https://forge.test/pr/7", "abc123"
		})
	}},
	{"run ended: pull request for the merge gate run, input waiting", func(Job) Event {
		return with(succeeded(runnerv1.OutcomePRReady, "Opened a fix."), func(e *RunEnded) {
			e.PR, e.MergeGateHead, e.UnreadInput = openPR, "abc123", true
		})
	}},
	{"run ended: pull request ready but none open", func(Job) Event {
		return succeeded(runnerv1.OutcomePRReady, "Opened a fix.")
	}},
	{"run ended: no change", func(Job) Event { return succeeded(runnerv1.OutcomeNoChange, "Nothing to do.") }},
	{"run ended: no change, pull request left open", func(Job) Event {
		return with(succeeded(runnerv1.OutcomeNoChange, "Left it for review."), func(e *RunEnded) { e.PR = openPR })
	}},
	{"run ended: no change, pull request merged", func(Job) Event {
		return with(succeeded(runnerv1.OutcomeNoChange, "Merged it."), func(e *RunEnded) {
			e.PR = &PR{Number: 7, Merged: true, OpenedAt: t0, ChangedAt: t0.Add(time.Hour)}
			e.Reviews = &Reviews{Count: 1, First: at(t0.Add(30 * time.Minute))}
			e.StepTriggers, e.MergeTriggers = true, true
		})
	}},
	{"run ended: reported failed, patch saved", func(Job) Event {
		return with(succeeded(runnerv1.OutcomeFailed, "Tests fail"), func(e *RunEnded) { e.PatchSaved = true })
	}},
	{"run ended: no report", func(Job) Event {
		return RunEnded{Run: "run_2", Status: runs.Succeeded, Reason: "result.json is missing", Retry: policies}
	}},
	{"run ended: step failed", func(Job) Event {
		return RunEnded{Run: "run_2", Status: runs.Failed, Report: &runnerv1.Report{Outcome: runnerv1.OutcomeFailed, Summary: "Lint failed."}, Retry: policies}
	}},
	{"run ended: timed out", func(Job) Event { return RunEnded{Run: "run_2", Status: runs.TimedOut, Retry: policies} }},
	{"run ended: refused", func(Job) Event {
		return RunEnded{Run: "run_2", Status: runs.Failed, Refused: "Jidoka could not load the saved checkpoint for this run.", Retry: policies}
	}},
	{"cannot run", func(Job) Event { return CannotRun{Reason: `Pipeline "fix" is not in the factory.`} }},
	{"queue timed out", func(Job) Event {
		return QueueTimedOut{Run: "run_2", Timeout: 30 * time.Minute, Reason: "no online runner has label gpu"}
	}},
	{"input added", func(Job) Event {
		return InputAdded{Input: Input{Kind: "comment", By: "ana", Body: "Also fix the docs."}}
	}},
	{"input added, automation busy", func(Job) Event {
		return InputAdded{Input: Input{Kind: "ci", By: "jidoka", Body: "CI failed."}, ScheduleBusy: true}
	}},
	{"gate approved", func(Job) Event {
		return GateApproved{By: "ana", Reason: "looks right", NextStep: "implement", CheckpointRun: "run_1"}
	}},
	{"gate approved, no checkpoint", func(Job) Event {
		return GateApproved{By: "ana", NextStep: "implement"}
	}},
	{"gate denied", func(Job) Event { return GateDenied{By: "ana", Reason: "wrong plan"} }},
	{"gate timed out", func(Job) Event { return GateTimedOut{} }},
	{"cancel", func(Job) Event { return Cancel{By: "ana"} }},
	{"run again", func(Job) Event {
		return RunAgain{By: "ana", Touch: TouchReply, Comments: []Comment{{Body: "Try again.", Key: "linear:c1"}}}
	}},
	{"run again from a step", func(Job) Event {
		return RunAgain{By: "ana", Touch: TouchRerun, Comments: []Comment{{Body: "Retry from step test."}}, FromStep: "test", CheckpointRun: "run_1"}
	}},
	{"run again from a step, no checkpoint", func(Job) Event {
		return RunAgain{By: "ana", Touch: TouchRerun, FromStep: "test"}
	}},
	{"run again, still busy", func(Job) Event { return RunAgain{By: "ana", Touch: TouchRerun, Busy: true} }},
	{"pull request seen open", func(j Job) Event {
		return PRSeen{Listed: j.Generation(), Number: 8, State: PROpen, At: now, OpenedAt: t0.Add(time.Minute)}
	}},
	{"pull request seen merged", func(j Job) Event {
		return PRSeen{Listed: j.Generation(), Number: 7, State: PRMerged, At: now, Reviews: &Reviews{Count: 2}, MergeTriggers: true}
	}},
	{"pull request seen closed", func(j Job) Event {
		return PRSeen{Listed: j.Generation(), Number: 7, State: PRClosed, At: now}
	}},
	{"pull request seen, job changed since listed", func(j Job) Event {
		return PRSeen{Listed: Generation{State: j.State, PRStateAt: at(t0.Add(time.Minute))}, Number: 7, State: PRMerged, At: now}
	}},
	{"checks seen merged", func(j Job) Event {
		return ChecksSeen{Listed: j.Generation(), Merged: true, At: now, Message: "Merged.", MergeTriggers: true}
	}},
	{"checks seen failed", func(j Job) Event {
		return ChecksSeen{Listed: j.Generation(), Failed: true, At: now, Message: "Check test failed."}
	}},
	{"checks seen still running", func(j Job) Event {
		return ChecksSeen{Listed: j.Generation(), Watch: "watch-2"}
	}},
	{"checks seen unchanged", func(j Job) Event {
		return ChecksSeen{Listed: j.Generation(), Watch: j.Shipping}
	}},
	{"steward requeue", func(j Job) Event {
		return StewardRequeue{Listed: j.Generation(), Retry: RetryPolicy{Retries: 2, Backoff: 5 * time.Minute}, Prompt: "Fix the failing check."}
	}},
	{"steward requeue, retries used up", func(j Job) Event {
		return StewardRequeue{Listed: j.Generation(), Retry: RetryPolicy{Retries: 1}, Prompt: "Fix the failing check."}
	}},
}

// TestDecideMatchesTheGoldenTable runs every event against a job in every
// state and compares the results with testdata/decide.golden. Run with
// -update to rewrite it, then read the diff: it is the change in behavior.
func TestDecideMatchesTheGoldenTable(t *testing.T) {
	got := table()
	path := "testdata/decide.golden"
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/jobs -update)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("Decide no longer matches %s. If the change is intended, run go test ./internal/jobs -update and review the diff.\n%s", path, firstDifference(got, want))
	}
}

// TestEveryAcceptedEventAppendsExactlyOneLogEntryFirst checks that the job's event
// log misses no change: an event a job takes returns one Append, ahead of the other
// effects, and an event it cannot take returns none.
func TestEveryAcceptedEventAppendsExactlyOneLogEntryFirst(t *testing.T) {
	for _, in := range jobIn {
		for _, e := range events {
			_, effects, err := Decide(in.job, e.event(in.job), now)
			appends := 0
			for _, effect := range effects {
				if _, ok := effect.(Append); ok {
					appends++
				}
			}
			if err != nil {
				if appends != 0 {
					t.Errorf("%s | %s is illegal but returned %d appends", in.name, e.name, appends)
				}
				continue
			}
			if _, first := effects[0].(Append); !first || appends != 1 {
				t.Errorf("%s | %s returned %d appends, first = %v, want exactly one, first", in.name, e.name, appends, first)
			}
		}
	}
}

// TestOnlyATracedJobOwesSpans checks the two moments ADR 0011 sends spans: a run's subtree
// when it ends, and the job's own span when the job moves into a state it ended in.
func TestOnlyATracedJobOwesSpans(t *testing.T) {
	for _, in := range jobIn {
		for _, e := range events {
			event := e.event(in.job)
			next, effects, err := Decide(in.job, event, now)
			if err != nil {
				continue
			}
			var wantRun, wantJob bool
			if ended, ok := event.(RunEnded); ok && in.job.TraceID != "" {
				wantRun = ended.Run != ""
			}
			wantJob = in.job.TraceID != "" && next.State != in.job.State && (next.State == Done || next.State == Failed || next.State == Cancelled)
			var gotRun, gotJob int
			for _, effect := range effects {
				if trace, ok := effect.(Trace); ok {
					if trace.Run != "" {
						gotRun++
					} else {
						gotJob++
					}
				}
			}
			if gotRun != btoi(wantRun) || gotJob != btoi(wantJob) {
				t.Errorf("%s | %s: %d run traces and %d job traces, want %d and %d", in.name, e.name, gotRun, gotJob, btoi(wantRun), btoi(wantJob))
			}
		}
	}
}

// TestAJobDropsItsScreenshotsOnceNothingShowsThem checks when the branch that holds a job's
// screenshots is deleted: on the move that ends the job, unless the job's pull request is still
// open and shows them, and then on the move that sees it merge or close. A job that ends with its
// pull request open keeps them.
func TestAJobDropsItsScreenshotsOnceNothingShowsThem(t *testing.T) {
	// shown says whether nothing deletes the screenshots yet: the job has not ended, or its pull
	// request is open, as it is until Jidoka sees it merge or close.
	shown := func(job Job) bool {
		ended := job.State == Done || job.State == Failed || job.State == Cancelled
		open := job.PRNumber > 0 && job.PRState != PRMerged && job.PRState != PRClosed
		return !ended || job.State != Done && open
	}
	dropped, kept := 0, 0
	for _, in := range jobIn {
		for _, e := range events {
			next, effects, err := Decide(in.job, e.event(in.job), now)
			if err != nil {
				continue
			}
			drops := 0
			for _, effect := range effects {
				if _, ok := effect.(DropScreenshots); ok {
					drops++
				}
			}
			want := shown(in.job) && !shown(next)
			if drops != btoi(want) {
				t.Errorf("%s | %s -> %s: %d drops, want %d", in.name, e.name, next.State, drops, btoi(want))
			}
			if want {
				dropped++
			}
			if in.job.State != next.State && next.State == Cancelled && !want {
				kept++
			}
		}
	}
	if dropped == 0 || kept == 0 {
		t.Fatalf("%d moves drop screenshots and %d cancel a job with its pull request open, want some of each", dropped, kept)
	}

	// A job run again after it ended may push them again, so it owes the drop again.
	job, _, err := Decide(Job{State: Done, UpdatedAt: t0}, RunAgain{By: "ana", Touch: TouchRerun}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, effects, err := Decide(job, succeeded(runnerv1.OutcomeNoChange, "Nothing to do."), now); err != nil || !slices.Contains(effects, Effect(DropScreenshots{})) {
		t.Fatalf("a job that ended again: effects = %v, err = %v, want a drop", effects, err)
	}
}

// TestAnEvalJobMovesAlikeAndReachesNothingOutside checks that an eval job makes every move a
// job makes, with every effect but those that act outside Jidoka: linked jobs, webhook
// messages and tracker updates.
func TestAnEvalJobMovesAlikeAndReachesNothingOutside(t *testing.T) {
	// outsideEffect names the effects an eval job must never get, apart from the code it tests.
	outsideEffect := func(effect Effect) bool {
		switch effect.(type) {
		case StartLinked, Notify, Tell:
			return true
		}
		return false
	}
	withoutAppend := func(effects []Effect) []Effect {
		return slices.DeleteFunc(slices.Clone(effects), func(effect Effect) bool { _, ok := effect.(Append); return ok })
	}
	outside, handedOver := 0, 0
	for _, in := range jobIn {
		eval := in.job
		eval.Eval = true
		for _, e := range events {
			want, wantEffects, wantErr := Decide(in.job, e.event(in.job), now)
			got, gotEffects, gotErr := Decide(eval, e.event(eval), now)
			if (wantErr == nil) != (gotErr == nil) {
				t.Errorf("%s | %s: eval error = %v, job error = %v", in.name, e.name, gotErr, wantErr)
				continue
			}
			if wantErr != nil {
				continue
			}
			got.Eval = false
			// An eval job never starts waiting to merge, so only a job with no wait yet says
			// something about it.
			if in.job.Shipping == "" {
				if got.Shipping != "" {
					t.Errorf("%s | %s: eval job waits to merge: %q", in.name, e.name, got.Shipping)
				}
				if want.Shipping != "" {
					handedOver++
				}
			}
			got.Shipping = want.Shipping
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s | %s: eval job became %+v, job became %+v", in.name, e.name, got, want)
			}
			kept := slices.DeleteFunc(withoutAppend(wantEffects), outsideEffect)
			outside += len(withoutAppend(wantEffects)) - len(kept)
			if !reflect.DeepEqual(withoutAppend(gotEffects), kept) {
				t.Errorf("%s | %s: eval effects = %v, want %v", in.name, e.name, gotEffects, kept)
			}
		}
	}
	if outside == 0 || handedOver == 0 {
		t.Fatal("no move in the table reaches outside or waits to merge, so the test proves nothing")
	}
}

// TestARunOutOfTurnOwesOnlyItsSubtree checks the end of a run its job does not take, in every
// state: a traced job is sent the run's subtree and never its own span, an untraced one nothing.
func TestARunOutOfTurnOwesOnlyItsSubtree(t *testing.T) {
	for _, in := range jobIn {
		var want []Effect
		if in.job.TraceID != "" {
			want = []Effect{Trace{Run: "run_9"}}
		}
		if got := OutOfTurn(in.job, "run_9"); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: effects = %v, want %v", in.name, got, want)
		}
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// TestTheRunSubtreeIsSentBeforeTheJobSpan checks the order of a move that does both, so the job
// span's row follows its children's.
func TestTheRunSubtreeIsSentBeforeTheJobSpan(t *testing.T) {
	_, effects, err := Decide(Job{State: Working, TraceID: traceID, UpdatedAt: t0}, RunEnded{Run: "run_9", Status: runs.Failed}, now)
	if err != nil {
		t.Fatal(err)
	}
	var traced []Effect
	for _, effect := range effects {
		if trace, ok := effect.(Trace); ok {
			traced = append(traced, trace)
		}
	}
	if len(traced) != 2 || traced[0] != (Trace{Run: "run_9"}) || traced[1] != (Trace{}) {
		t.Errorf("traces = %v, want the run, then the job", traced)
	}
}

// TestTheArchitectureTableIsInTheGoldenTable checks that every move
// ARCHITECTURE.md lists is a row of the golden table, so the docs cannot
// drift from Decide.
func TestTheArchitectureTableIsInTheGoldenTable(t *testing.T) {
	doc, err := os.ReadFile("../../ARCHITECTURE.md")
	if err != nil {
		t.Fatal(err)
	}
	golden := strings.Split(string(table()), "\n")
	_, moves, found := strings.Cut(string(doc), "| From | Event | To |\n| --- | --- | --- |\n")
	if !found {
		t.Fatal("ARCHITECTURE.md has no | From | Event | To | table")
	}
	rows := 0
	for line := range strings.Lines(moves) {
		cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
		if len(cells) != 3 {
			break
		}
		rows++
		from, event, to := strings.TrimSpace(cells[0]), strings.TrimSpace(cells[1]), strings.TrimSpace(cells[2])
		if want := fmt.Sprintf("%s | %s | -> %s", from, event, to); !slices.Contains(golden, want) {
			t.Errorf("ARCHITECTURE.md lists %q, which is not a row of the golden table", want)
		}
	}
	if rows == 0 {
		t.Error("ARCHITECTURE.md's | From | Event | To | table has no rows")
	}
}

// table renders one row per job and event: the state it moves to, what
// changes on the job, and the effects, or why the job cannot take the event.
func table() []byte {
	var out bytes.Buffer
	fmt.Fprintf(&out, "# Every job state against every event, from Decide. Rewrite with -update.\n")
	fmt.Fprintf(&out, "# now = %s\n", now.Format(time.RFC3339))
	for _, in := range jobIn {
		fmt.Fprintf(&out, "\n## %s\n", in.name)
		for _, e := range events {
			next, effects, err := Decide(in.job, e.event(in.job), now)
			fmt.Fprintf(&out, "%s | %s | ", in.name, e.name)
			var illegal *IllegalError
			if errors.As(err, &illegal) {
				fmt.Fprintf(&out, "illegal: %v\n", illegal.Reason)
				continue
			}
			fmt.Fprintf(&out, "-> %s\n", next.State)
			for _, line := range diff(in.job, next) {
				fmt.Fprintf(&out, "    set %s\n", line)
			}
			for _, effect := range effects {
				fmt.Fprintf(&out, "    do  %s\n", effect)
			}
		}
	}
	return out.Bytes()
}

// diff lists the fields of a job that change, other than its state.
func diff(before, after Job) []string {
	var lines []string
	b, a := reflect.ValueOf(before), reflect.ValueOf(after)
	for i := range b.NumField() {
		name := b.Type().Field(i).Name
		if name == "State" {
			continue
		}
		if !reflect.DeepEqual(b.Field(i).Interface(), a.Field(i).Interface()) {
			lines = append(lines, fmt.Sprintf("%s = %s", name, show(a.Field(i))))
		}
	}
	return lines
}

func show(v reflect.Value) string {
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return "nil"
		}
		v = v.Elem()
	}
	switch value := v.Interface().(type) {
	case time.Time:
		return value.Format(time.RFC3339)
	case Gate:
		var parts []string
		for i := range v.NumField() {
			if field := v.Field(i); !field.IsZero() {
				parts = append(parts, v.Type().Field(i).Name+":"+show(field))
			}
		}
		return "{" + strings.Join(parts, " ") + "}"
	case Retries:
		var parts []string
		for failure, count := range value {
			if count > 0 {
				parts = append(parts, fmt.Sprintf("%s:%d", failureNames[failure], count))
			}
		}
		return "{" + strings.Join(parts, " ") + "}"
	case Reviews:
		first := "nil"
		if value.First != nil {
			first = value.First.Format(time.RFC3339)
		}
		return fmt.Sprintf("{Count:%d First:%s}", value.Count, first)
	}
	return fmt.Sprintf("%q", fmt.Sprint(v.Interface()))
}

// failureNames name each kind of failure as a pipeline's retry: block does.
var failureNames = [failures]string{RunnerLost: "runner_lost", RunFailed: "run_failed", ChecksFailed: "checks_failed"}

func firstDifference(got, want []byte) string {
	gotLines, wantLines := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
	for i := range max(len(gotLines), len(wantLines)) {
		var g, w string
		if i < len(gotLines) {
			g = gotLines[i]
		}
		if i < len(wantLines) {
			w = wantLines[i]
		}
		if g != w {
			return fmt.Sprintf("line %d:\n  got:  %s\n  want: %s", i+1, g, w)
		}
	}
	return ""
}
