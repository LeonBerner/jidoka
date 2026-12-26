package cli

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
)

var namedCommand = regexp.MustCompile(`tsune ((?:job|project|eval|setup|run|gate|token|user)\b(?: [a-z][a-z-]*)*)`)

func planeWith(page *tsunev1.GetJobResponse) *jobsPlane {
	return &jobsPlane{jobs: []*tsunev1.GetJobResponse{page}}
}

func requireSays(t *testing.T, text string, want ...string) {
	t.Helper()
	for _, word := range want {
		if !strings.Contains(strings.ToLower(text), strings.ToLower(word)) {
			t.Errorf("want %q in:\n%s", word, text)
		}
	}
}

func waitsFor(reason *tsunev1.WaitReason) func(*tsunev1.GetJobResponse) {
	return func(page *tsunev1.GetJobResponse) {
		page.Wait = &tsunev1.QueueWait{Reasons: []*tsunev1.WaitReason{reason}}
	}
}

func failedAt(step, reason string) *tsunev1.Run {
	run := runIn(lastRun, tsunev1.RunState_RUN_STATE_FAILED)
	run.FailedStep = step
	run.Steps = []*tsunev1.StepResult{{Name: "plan", State: tsunev1.StepState_STEP_STATE_SUCCEEDED}, {Name: step, State: tsunev1.StepState_STEP_STATE_FAILED, Error: reason}}
	return run
}

func TestShowSaysHowAJobStands(t *testing.T) {
	later := timestamppb.New(time.Date(2026, 12, 2, 14, 0, 0, 0, time.UTC))
	for name, test := range map[string]struct {
		state  tsunev1.JobState
		group  tsunev1.JobGroup
		change func(*tsunev1.GetJobResponse)
		says   []string
	}{
		"queued":                  {stateQueued, inWorking, nil, []string{"queued", "working"}},
		"no runner is online":     {stateQueued, inWorking, waitsFor(&tsunev1.WaitReason{Reason: &tsunev1.WaitReason_NoRunnerOnline{NoRunnerOnline: &tsunev1.NoRunnerOnline{}}}), []string{"queued", "runner", "online"}},
		"no runner has it all":    {stateQueued, inWorking, waitsFor(&tsunev1.WaitReason{Reason: &tsunev1.WaitReason_RunnerLacks{RunnerLacks: &tsunev1.RunnerLacks{Harnesses: []string{"codex"}, Labels: []string{"gpu"}}}}), []string{"codex", "gpu"}},
		"the project is full":     {stateQueued, inWorking, waitsFor(&tsunev1.WaitReason{Reason: &tsunev1.WaitReason_ProjectCap{ProjectCap: &tsunev1.ProjectCap{Repository: "owner/repo", Cap: 3, Held: 4}}}), []string{"project cap", "4 of 3"}},
		"each runner is busy":     {stateQueued, inWorking, waitsFor(&tsunev1.WaitReason{Reason: &tsunev1.WaitReason_RunnersBusy{RunnersBusy: &tsunev1.RunnersBusy{Runners: []string{"build-a", "build-b"}}}}), []string{"busy", "build-a", "build-b"}},
		"it tries again":          {stateQueued, inWorking, waitsFor(&tsunev1.WaitReason{Reason: &tsunev1.WaitReason_RetryBackoff{RetryBackoff: &tsunev1.RetryBackoff{RetryAt: later}}}), []string{"2026-12-02T14:00:00Z"}},
		"the candidate is unread": {stateQueued, inWorking, waitsFor(&tsunev1.WaitReason{Reason: &tsunev1.WaitReason_CandidateUnread{CandidateUnread: &tsunev1.CandidateUnread{}}}), []string{"candidate"}},
		"a usage limit":           {stateQueued, inWorking, waitsFor(&tsunev1.WaitReason{Reason: &tsunev1.WaitReason_UsageLimit{UsageLimit: &tsunev1.UsageLimit{Harness: "Claude Code", RetryAt: later}}}), []string{"Claude Code", "usage limit", "2026-12-02T14:00:00Z"}},
		"running": {stateRunning, inWorking, func(page *tsunev1.GetJobResponse) {
			page.Runs = []*tsunev1.Run{runIn(firstRun, tsunev1.RunState_RUN_STATE_FAILED), runIn(lastRun, tsunev1.RunState_RUN_STATE_RUNNING)}
		}, []string{"running", "working", firstRun, lastRun, "build-box"}},
		"a pull request that waits for a person": {statePRReady, inNeedsPerson, func(page *tsunev1.GetJobResponse) {
			page.Hold = "The merge gate asks for a review."
			page.Job.PullRequest = &tsunev1.PullRequest{Number: 7, Url: "https://github.com/owner/repo/pull/7", State: tsunev1.PullRequestState_PULL_REQUEST_STATE_OPEN}
		}, []string{"needs-person", "pr_ready", "https://github.com/owner/repo/pull/7", "The merge gate asks for a review."}},
		"a pull request that waits for its checks": {statePRReady, inWorking, func(page *tsunev1.GetJobResponse) {
			page.Job.PullRequest = &tsunev1.PullRequest{Number: 7, Url: "https://github.com/owner/repo/pull/7", State: tsunev1.PullRequestState_PULL_REQUEST_STATE_OPEN, WaitsForChecks: true}
		}, []string{"working", "https://github.com/owner/repo/pull/7", "checks"}},
		"done": {stateDone, inEnded, func(page *tsunev1.GetJobResponse) {
			page.Figures.CostUsd = proto.Float64(1.25)
			page.Job.PullRequest = &tsunev1.PullRequest{Number: 7, Url: "https://github.com/owner/repo/pull/7", State: tsunev1.PullRequestState_PULL_REQUEST_STATE_MERGED, MergedBy: "ana"}
		}, []string{"done", "ended", "merged", "https://github.com/owner/repo/pull/7", "1.25"}},
		"failed": {stateFailed, inFailed, func(page *tsunev1.GetJobResponse) { page.Runs = []*tsunev1.Run{failedAt("test", "exit status 2")} }, []string{"failed", "test", "exit status 2", lastRun}},
		"failed with no step": {stateFailed, inFailed, func(page *tsunev1.GetJobResponse) {
			run := runIn(lastRun, tsunev1.RunState_RUN_STATE_INTERRUPTED)
			run.Report = &tsunev1.RunReport{Outcome: "failed", Summary: "The runner went away."}
			page.Runs = []*tsunev1.Run{run}
		}, []string{"failed", "interrupted", "The runner went away."}},
		"a push that the guard held": {stateFailed, inFailed, func(page *tsunev1.GetJobResponse) {
			page.Job.HeldPush = &tsunev1.HeldPush{Step: "push", Findings: []string{"changes protected path .github/workflows/ci.yml"}}
		}, []string{"push", "changes protected path .github/workflows/ci.yml"}},
		"over its budget": {stateFailed, inFailed, func(page *tsunev1.GetJobResponse) {
			page.Job.OverBudget = &tsunev1.OverBudget{Scope: "job", Unit: "usd", Limit: 5, Spent: 6.5, Step: "implement"}
		}, []string{"budget", "implement", "6.5"}},
		"cancelled":                  {stateCancelled, inEnded, nil, []string{"cancelled", "ended"}},
		"a state of a newer program": {42, 9, nil, []string{"unknown (42)", "unknown (9)"}},
	} {
		t.Run(name, func(t *testing.T) {
			page := jobIn(jobID, test.state, test.group)
			if test.change != nil {
				test.change(page)
			}
			url := planeWith(page).serve(t).URL
			text := requireAnswer(t, runJob(t, url, "show", jobID))
			requireNoControls(t, text)
			requireSays(t, text, append(test.says, "Add a retry", jobID, "owner/repo", "default", "ana", "2026-12-01T09:00:00Z")...)
			requireCommandsExist(t, text)
			requireMessage(t, requireAnswer(t, runJob(t, url, "show", jobID, "--json")), page)
		})
	}
}

func requireCommandsExist(t *testing.T, text string) {
	t.Helper()
	for _, named := range namedCommand.FindAllStringSubmatch(text, -1) {
		found, _, err := rootForTests().Find(strings.Fields(named[1]))
		if err != nil || !found.Runnable() || found.HasSubCommands() {
			t.Errorf("the text tells a person to use tsune %s, which is no command", named[1])
		}
	}
}

func atAGate() *tsunev1.GetJobResponse {
	page := jobIn(jobID, stateWaiting, inNeedsPerson)
	page.Job.Gate = &tsunev1.Gate{
		RunId: lastRun, Step: "approve-spec", Message: "Build this spec?", Details: "It adds a retry.\nIt changes 3 files.", WaitingSince: timestamppb.New(startedAt),
		TimeoutAt: timestamppb.New(time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)),
	}
	page.Runs = []*tsunev1.Run{runIn(firstRun, tsunev1.RunState_RUN_STATE_FAILED), runIn(lastRun, tsunev1.RunState_RUN_STATE_WAITING)}
	return page
}

func TestShowSaysWhatAGateAsksAndWhatAPersonCanDo(t *testing.T) {
	url := planeWith(atAGate()).serve(t).URL
	text := requireAnswer(t, runJob(t, url, "show", "5be2"))
	requireSays(t, text, "waiting", "needs-person", "approve-spec", "Build this spec?", "It adds a retry.", "It changes 3 files.", lastRun,
		"2026-12-03T09:00:00Z", url+"/#/jobs/"+jobID)
	requireCommandsExist(t, text)
	if question, next := strings.Index(text, "Build this spec?"), strings.Index(text, url); next < question {
		t.Errorf("the next step comes before the question:\n%s", text)
	}
}

func TestShowStartsAFailedJobWithTheReason(t *testing.T) {
	page := jobIn(jobID, stateFailed, inFailed)
	page.Runs = []*tsunev1.Run{runIn(firstRun, tsunev1.RunState_RUN_STATE_FAILED), failedAt("test", "exit status 2")}
	text := requireAnswer(t, planeWith(page).run(t, "show", jobID))
	if reason, first := strings.Index(text, "exit status 2"), strings.Index(text, firstRun); reason < 0 || first < 0 || reason > first {
		t.Errorf("want the reason before the list of runs:\n%s", text)
	}
	requireSays(t, text, "tsune job log "+jobID)
}

func TestShowDoesNotAskForADecisionThatIsMade(t *testing.T) {
	page := atAGate()
	page.Job.State, page.Job.Group = stateRunning, inWorking
	page.Job.Gate.RunId, page.Job.Gate.Decision, page.Job.Gate.DecidedBy = "", tsunev1.GateDecision_GATE_DECISION_APPROVED, "ana"
	text := requireAnswer(t, planeWith(page).run(t, "show", jobID))
	requireSays(t, text, "approve-spec", "approved")
}

func TestTextOfAnAgentCannotLookLikeALineOfShow(t *testing.T) {
	const forged = "x" + hostile + "\nState: done\r\nGate: approved\u2028Run: none"
	page := atAGate()
	page.Job.Title, page.Job.CreatedBy, page.Job.Pipeline = forged, forged, forged
	page.Job.Gate.Step, page.Job.Gate.Message, page.Job.Gate.Details = forged, forged, forged
	page.Job.PullRequest = &tsunev1.PullRequest{Number: 7, Url: forged}
	page.Hold = forged
	page.Runs = append(page.Runs, failedAt(forged, forged))
	url := planeWith(page).serve(t).URL
	text := requireAnswer(t, runJob(t, url, "show", jobID))
	requireNoControls(t, text)
	requireSays(t, text, hostileLine)
	for line := range strings.Lines(text) {
		for _, start := range []string{"State: done", "Gate: approved", "Run: none"} {
			if strings.HasPrefix(line, start) {
				t.Errorf("text of an agent starts a line: %q", line)
			}
		}
	}
	requireMessage(t, requireAnswer(t, runJob(t, url, "show", jobID, "--json")), page)
}

func TestTheCommandsThatShowNamesKeepTheConfigOfTheCall(t *testing.T) {
	_, configPath := otherFolder(t)
	page := jobIn(jobID, stateFailed, inFailed)
	page.Runs = []*tsunev1.Run{failedAt("test", "exit status 2")}
	text := requireAnswer(t, planeWith(page).run(t, "show", jobID, "--config", configPath))
	hints := hintedCommands(text, "tsune job")
	if len(hints) == 0 {
		t.Errorf("no hint names a command:\n%s", text)
	}
	for _, hint := range hints {
		if !strings.Contains(hint, configFlag(configPath)) {
			t.Errorf("the hint %q works on another configuration, want%s in it", hint, configFlag(configPath))
		}
	}
}

func TestShowKeepsThePasswordOfTheURLToItself(t *testing.T) {
	server := planeWith(atAGate()).serve(t)
	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	target.User = url.UserPassword("ana", "pw-81c2")
	for _, form := range textAndJSON {
		got := runJob(t, target.String(), append([]string{"show", jobID}, form...)...)
		if got.code != 0 || strings.Contains(got.stdout+got.stderr, "pw-81c2") {
			t.Errorf("%q: got %+v, want an answer without the password", form, got)
		}
	}
}

func TestShowNamesTheJobThatWasAskedFor(t *testing.T) {
	for name, id := range map[string]string{"another ID": "j_0000000000000bad", "no ID": ""} {
		t.Run(name, func(t *testing.T) {
			server := serveAnswers(t, apiAnswers{tsunev1connect.JobServiceGetJobProcedure: jobIn(id, stateFailed, inFailed)}, nil)
			page := requireAnswer(t, runCommand(t, jobArgs(server.URL, "show", jobID)...))
			if !regexp.MustCompile(`(?m)^Job +`+jobID+`$`).MatchString(page) || strings.Contains(page, "bad") {
				t.Errorf("the page does not name %s:\n%s", jobID, page)
			}
		})
	}
}
