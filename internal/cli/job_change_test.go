package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/api/tsune/revision"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/identity"
	"github.com/LeonBerner/tsune/internal/runs"
	"github.com/LeonBerner/tsune/internal/terminaltest"
)

var changes = map[string][]string{"cancel": nil, "rerun": nil, "reply": {"Use the other API"}, "fork": nil, "delete": {"--yes"}}

const forkedJob = "j_f0f0f0f0f0f0f0f0"

type changesPlane struct {
	*jobsPlane
	afterwork func(w http.ResponseWriter, r *http.Request) bool
	refusal   error
	replied   tsunev1.JobState
	changes   []proto.Message
	keys      map[string]bool
}

func changesOf(pages ...*tsunev1.GetJobResponse) *changesPlane {
	return &changesPlane{jobsPlane: &jobsPlane{jobs: pages}, keys: map[string]bool{}}
}

func (p *changesPlane) serve(t *testing.T) *recordingServer {
	t.Helper()
	mux := onlyServerService(atRevision(clientRevision))
	jobs, handler := tsunev1connect.NewJobServiceHandler(p, connect.WithReadMaxBytes(maxCall))
	mux.Handle("/api"+jobs, http.StripPrefix("/api", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p.afterwork == nil || r.URL.Path == tsunev1connect.JobServiceGetJobProcedure || r.URL.Path == tsunev1connect.JobServiceListJobsProcedure {
			handler.ServeHTTP(w, r)
			return
		}
		loseAnswer(handler, p.afterwork)(w, r)
	})))
	return recordCalls(t, mux)
}

func (p *changesPlane) change(id string, request proto.Message, to tsunev1.JobState) (*tsunev1.Job, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	page, err := p.find(id)
	if err != nil {
		return nil, err
	}
	p.changes = append(p.changes, proto.Clone(request))
	if p.refusal != nil {
		return nil, p.refusal
	}
	job := proto.CloneOf(page.Job)
	job.State, job.Group = to, inWorking
	return job, nil
}

func (p *changesPlane) CancelJob(_ context.Context, request *connect.Request[tsunev1.CancelJobRequest]) (*connect.Response[tsunev1.CancelJobResponse], error) {
	job, err := p.change(request.Msg.JobId, request.Msg, stateCancelled)
	return connect.NewResponse(&tsunev1.CancelJobResponse{Job: job}), err
}

func (p *changesPlane) RerunJob(_ context.Context, request *connect.Request[tsunev1.RerunJobRequest]) (*connect.Response[tsunev1.RerunJobResponse], error) {
	job, err := p.change(request.Msg.JobId, request.Msg, stateQueued)
	if job != nil {
		job.Budget = request.Msg.Budget
	}
	return connect.NewResponse(&tsunev1.RerunJobResponse{Job: job}), err
}

func (p *changesPlane) ReplyJob(_ context.Context, request *connect.Request[tsunev1.ReplyJobRequest]) (*connect.Response[tsunev1.ReplyJobResponse], error) {
	if size := len(strings.TrimSpace(request.Msg.Message)); size == 0 || size > 4096 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("a reply is at most 4096 bytes, and this one is %d", size))
	}
	to := stateQueued
	if page, err := p.find(request.Msg.JobId); err == nil && !isEnded(page.Job.State) {
		to = page.Job.State
	}
	job, err := p.change(request.Msg.JobId, request.Msg, cmp.Or(p.replied, to))
	return connect.NewResponse(&tsunev1.ReplyJobResponse{Job: job}), err
}

func (p *changesPlane) ForkJob(_ context.Context, request *connect.Request[tsunev1.ForkJobRequest]) (*connect.Response[tsunev1.ForkJobResponse], error) {
	job, err := p.change(request.Msg.JobId, request.Msg, stateQueued)
	if err != nil {
		return nil, err
	}
	if request.Msg.Key == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid request: key is required and at most 200 bytes"))
	}
	job.Id, job.ForkedFrom = forkedJob, request.Msg.JobId
	created := !p.keys[request.Msg.Key]
	p.keys[request.Msg.Key] = true
	return connect.NewResponse(&tsunev1.ForkJobResponse{Job: job, Created: created}), nil
}

func (p *changesPlane) DeleteJob(_ context.Context, request *connect.Request[tsunev1.DeleteJobRequest]) (*connect.Response[tsunev1.DeleteJobResponse], error) {
	_, err := p.change(request.Msg.JobId, request.Msg, stateDone)
	return connect.NewResponse(&tsunev1.DeleteJobResponse{}), err
}

func (p *changesPlane) one(t *testing.T) proto.Message {
	t.Helper()
	asked := p.asked()
	if len(asked) != 1 {
		t.Fatalf("the server got %d changes, want 1: %v", len(asked), asked)
	}
	return asked[0]
}

func (p *changesPlane) asked() []proto.Message {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.changes)
}

func runChange(t *testing.T, url string, stdin io.Reader, args ...string) commandRun {
	t.Helper()
	return runWithInput(t, stdin, slices.Concat([]string{"job", args[0], "--url", url, "--token", secretToken}, args[1:])...)
}

func failedJob() *tsunev1.GetJobResponse { return jobIn(jobID, stateFailed, inFailed) }

func TestAChangeNamesTheWholeIDAndTheTitleOfTheJobThatItFound(t *testing.T) {
	_, configPath := otherFolder(t)
	for command, more := range changes {
		for _, name := range []string{jobID, "5be2", "tsune/" + jobID} {
			t.Run(command+" "+name, func(t *testing.T) {
				plane := changesOf(failedJob(), jobIn(otherJob, stateFailed, inFailed))
				url := plane.serve(t).URL
				args := slices.Concat([]string{command, name}, more, []string{"--config", configPath})

				text := requireAnswer(t, runChange(t, url, unreadInput{t}, args...))

				if asked, ok := plane.one(t).(interface{ GetJobId() string }); !ok || asked.GetJobId() != jobID {
					t.Errorf("the server gets %v, want the whole ID", asked)
				}
				requireSays(t, text, jobID, `"Add a retry"`)
				if follow := map[string]string{"rerun": jobID, "reply": jobID, "fork": forkedJob}[command]; follow != "" {
					requireNextCommands(t, text, configPath, "tsune job show "+follow, "tsune job log "+follow)
				}
				requireCommandsExist(t, text)

				answer := map[string]proto.Message{"delete": &tsunev1.DeleteJobResponse{}}[command]
				job := failedJob().Job
				job.State, job.Group = stateQueued, inWorking
				switch command {
				case "cancel":
					job.State = stateCancelled
					answer = &tsunev1.CancelJobResponse{Job: job}
				case "rerun":
					answer = &tsunev1.RerunJobResponse{Job: job}
				case "reply":
					answer = &tsunev1.ReplyJobResponse{Job: job}
				case "fork":
					job.Id, job.ForkedFrom = forkedJob, jobID
					answer = &tsunev1.ForkJobResponse{Job: job, Created: true}
				}
				requireMessage(t, requireAnswer(t, runChange(t, url, unreadInput{t}, append(args, "--json")...)), answer)
			})
		}
	}
}

func TestAChangeTouchesNoJobThatTheNameDoesNotSettle(t *testing.T) {
	const second = "j_5be2ffffffffffff"
	two, page := []*tsunev1.GetJobResponse{failedJob(), failedJob()}, failedJob()
	two[1].Job.Id, two[1].Job.Title = second, "Another title"
	page.Job.Id = otherJob
	for command, more := range changes {
		for name, test := range map[string]struct {
			plane *changesPlane
			name  string
			exit  int
			kind  string
			says  []string
		}{
			"two matches":    {changesOf(two...), "5be2", 2, "usage", []string{jobID, second, "Add a retry", "Another title"}},
			"no match":       {changesOf(page), "5be2", 3, "not_found", []string{"j_5be2"}},
			"no such ID":     {changesOf(page), jobID, 3, "not_found", []string{jobID}},
			"no name":        {changesOf(two...), "", 2, "usage", nil},
			"too short":      {changesOf(page), "c0f", 2, "usage", nil},
			"another branch": {changesOf(page), "main", 2, "usage", nil},
		} {
			t.Run(command+"/"+name, func(t *testing.T) {
				url := test.plane.serve(t).URL
				args := append([]string{command, test.name}, more...)
				requireTextError(t, runChange(t, url, unreadInput{t}, args...), test.exit)
				requireSays(t, requireError(t, runChange(t, url, unreadInput{t}, append(args, "--json")...), test.exit, test.kind), test.says...)
				if len(test.plane.asked()) != 0 {
					t.Errorf("the server gets %v, want no change", test.plane.asked())
				}
			})
		}
	}
	for command := range changes {
		requireError(t, runCommand(t, "job", command, "--json"), 2, "usage")
		requireError(t, runCommand(t, "job", command, jobID, "a", "b", "--json"), 2, "usage")
	}
}

func TestARefusalNamesTheJobAndTheReason(t *testing.T) {
	for code, want := range map[connect.Code]struct {
		exit int
		name string
	}{
		connect.CodeFailedPrecondition: {4, "refused"}, connect.CodePermissionDenied: {6, "not_allowed"}, connect.CodeNotFound: {3, "not_found"}, connect.CodeInvalidArgument: {2, "usage"},
	} {
		for command, more := range changes {
			t.Run(command+"/"+code.String(), func(t *testing.T) {
				plane := changesOf(failedJob())
				plane.refusal = connect.NewError(code, errors.New("a reason of the server"))
				url := plane.serve(t).URL
				args := append([]string{command, "5be2"}, more...)
				text := runChange(t, url, unreadInput{t}, args...)
				requireTextError(t, text, want.exit)
				for _, said := range []string{text.stderr, requireError(t, runChange(t, url, unreadInput{t}, append(args, "--json")...), want.exit, want.name)} {
					requireSays(t, said, jobID, "Add a retry", "a reason of the server")
					if strings.Contains(said, "may have") {
						t.Errorf("the command says %q, and the server did refuse", said)
					}
				}
			})
		}
	}
}

func TestAChangeWhoseAnswerGotLostSaysSoAndIsNotSentAgain(t *testing.T) {
	wait := operatorCallTimeout
	operatorCallTimeout = 300 * time.Millisecond
	t.Cleanup(func() { operatorCallTimeout = wait })
	_, configPath := otherFolder(t)
	for name, test := range map[string]struct {
		answer func(w http.ResponseWriter, r *http.Request) bool
		exit   int
		kind   string
	}{
		"the connection breaks": {func(http.ResponseWriter, *http.Request) bool { return false }, 5, "unreachable"},
		"the server hangs":      {func(_ http.ResponseWriter, r *http.Request) bool { <-r.Context().Done(); return false }, 5, "unreachable"},
		"the server fails": {func(w http.ResponseWriter, r *http.Request) bool {
			refuseWith(connect.CodeInternal, "internal error")(w, r)
			return true
		}, 1, "failed"},
	} {
		for command, more := range changes {
			t.Run(command+"/"+name, func(t *testing.T) {
				plane := changesOf(failedJob())
				plane.afterwork = test.answer
				got := runChange(t, plane.serve(t).URL, unreadInput{t}, slices.Concat([]string{command, "5be2"}, more, []string{"--json", "--config", configPath})...)
				said := requireError(t, got, test.exit, test.kind)
				requireSays(t, said, "may have", jobID)
				if command == "fork" {
					if key := namedKey.FindStringSubmatch(said); key == nil || key[1] != plane.one(t).(*tsunev1.ForkJobRequest).Key {
						t.Errorf("the error is %q, want it to name the key of the request", said)
					}
				} else {
					requireNextCommands(t, said, configPath, "tsune job show "+jobID)
				}
				if strings.Contains(said, "Use the other API") {
					t.Errorf("the error repeats the text of the person: %q", said)
				}
				plane.one(t)
			})
		}
	}
}

func TestCtrlCDuringAChangeSaysThatItMayHaveWorked(t *testing.T) {
	for command, more := range changes {
		t.Run(command, func(t *testing.T) {
			ctx, interrupt := context.WithCancel(t.Context())
			defer interrupt()
			plane := changesOf(failedJob())
			plane.afterwork = func(_ http.ResponseWriter, r *http.Request) bool {
				interrupt()
				<-r.Context().Done()
				return false
			}
			args := jobArgs(plane.serve(t).URL, slices.Concat([]string{command, jobID, "--json"}, more)...)
			var stdout, stderr bytes.Buffer
			code := Execute(ctx, args, unreadInput{t}, &stdout, &stderr, "test")
			requireError(t, commandRun{code, stdout.String(), stderr.String()}, 130, "interrupted")
			requireSays(t, stderr.String(), "may have", jobID)
		})
	}
}

func TestDeleteAsksAndOnlyAYesDeletes(t *testing.T) {
	const ctrlD = "\x04"
	for typed, deletes := range map[string]bool{"y\n": true, "yes\n": true, "Y\n": true, "n\n": false, "\n": false, "yep\n": false, "delete\n": false, ctrlD: false} {
		t.Run(fmt.Sprintf("%q", typed), func(t *testing.T) {
			plane := changesOf(failedJob())
			plane.jobs[0].Job.Title = "Add a retry" + hostile
			got, seen := runWithTerminal(t, answers{typed: typed, stdin: true, stderr: true}, jobArgs(plane.serve(t).URL, "delete", "5be2")...)
			requireSays(t, seen, "Delete "+jobID, "Add a retry"+hostileLine, "saved patches", "logs", "[y/N]")
			if want := map[bool]int{true: 0, false: 4}[deletes]; got.code != want || (len(plane.asked()) == 1) != deletes {
				t.Errorf("exit code = %d and %d changes, want %d; the terminal shows:\n%s", got.code, len(plane.asked()), want, seen)
			}
			if !deletes && got.stdout != "" {
				t.Errorf("stdout = %q, want nothing", got.stdout)
			}
		})
	}
}

func TestDeleteWithNobodyToAskNeedsYes(t *testing.T) {
	for name, test := range map[string]struct {
		terminal answers
		args     []string
	}{
		"a script that pipes a yes": {answers{}, nil},
		"nobody sees the question":  {answers{stdin: true}, nil},
		"nobody can type":           {answers{stderr: true}, nil},
		"a program that reads JSON": {answers{typed: "y\n", stdin: true, stderr: true}, []string{"--json"}},
	} {
		t.Run(name, func(t *testing.T) {
			plane := changesOf(failedJob())
			got, seen := runWithTerminal(t, test.terminal, jobArgs(plane.serve(t).URL, append([]string{"delete", jobID}, test.args...)...)...)
			if got.code != 2 || got.stdout != "" || len(plane.asked()) != 0 {
				t.Errorf("got %+v and %d changes, want exit code 2 and no change", got, len(plane.asked()))
			}
			requireSays(t, got.stderr+seen, "--yes")
			if strings.Contains(got.stderr+seen, "[y/N]") {
				t.Errorf("the command asks, and nobody can answer:\n%s", got.stderr+seen)
			}
		})
	}
	plane := changesOf(failedJob())
	requireAnswer(t, runChange(t, plane.serve(t).URL, unreadInput{t}, "delete", jobID, "--yes"))
	plane.one(t)
}

func TestCtrlCAtTheQuestionDeletesNothing(t *testing.T) {
	plane := changesOf(failedJob())
	screen, terminal := terminaltest.Open(t)
	terminal.Fd()
	ctx, interrupt := context.WithCancel(t.Context())
	defer interrupt()
	go func() {
		var seen []byte
		for part := make([]byte, 256); ; {
			n, err := screen.Read(part)
			if seen = append(seen, part[:n]...); bytes.Contains(seen, []byte("[y/N]")) {
				interrupt()
			}
			if err != nil {
				return
			}
		}
	}()
	url := plane.serve(t).URL
	ended := make(chan int, 1)
	go func() {
		ended <- Execute(ctx, jobArgs(url, "delete", jobID), terminal, io.Discard, terminal, "test")
	}()
	select {
	case code := <-ended:
		if code != 130 || len(plane.asked()) != 0 {
			t.Errorf("exit code = %d and %d changes, want 130 and none", code, len(plane.asked()))
		}
	case <-time.After(10 * time.Second):
		t.Error("Ctrl+C does not end the question")
	}
}

func TestOnlyDeleteAsks(t *testing.T) {
	for command, more := range changes {
		if command == "delete" {
			continue
		}
		got, seen := runWithTerminal(t, answers{stdin: true, stderr: true}, jobArgs(changesOf(failedJob()).serve(t).URL, append([]string{command, jobID}, more...)...)...)
		if got.code != 0 || seen != "" {
			t.Errorf("job %s gives %+v and shows %q, want no question", command, got, seen)
		}
	}
	if help := requireAnswer(t, runCommand(t, "job", "delete", "--help")); regexp.MustCompile(`-y\b`).MatchString(strings.ReplaceAll(help, "--yes", "")) {
		t.Errorf("--yes has a short form, which a person types without a thought:\n%s", help)
	}
}

func TestDeleteOfAJobThatStillWorksNamesCancel(t *testing.T) {
	_, configPath := otherFolder(t)
	checked := jobIn(jobID, tsunev1.JobState_JOB_STATE_PR_READY, inWorking)
	checked.Job.PullRequest = &tsunev1.PullRequest{Number: 7, State: tsunev1.PullRequestState_PULL_REQUEST_STATE_OPEN, WaitsForChecks: true}
	for reason, page := range map[string]*tsunev1.GetJobResponse{
		"the job is still running":                         jobIn(jobID, stateRunning, inWorking),
		"the job waits for the checks of its pull request": checked,
	} {
		plane := changesOf(page)
		plane.refusal = connect.NewError(connect.CodeFailedPrecondition, errors.New(reason))
		got := runChange(t, plane.serve(t).URL, unreadInput{t}, "delete", jobID, "--yes", "--json", "--config", configPath)
		said := requireError(t, got, 4, "refused")
		requireSays(t, said, reason)
		requireNextCommands(t, said, configPath, "tsune job cancel "+jobID)
		plane.one(t)
	}
}

func TestARefusedDeleteOfAJobThatEndedDoesNotNameCancel(t *testing.T) {
	_, configPath := otherFolder(t)
	for state, want := range map[tsunev1.JobState]string{stateCancelled: "its runner still stops the work. Try again soon", stateFailed: "may run again", stateDone: "may run again"} {
		plane := changesOf(jobIn(jobID, state, inEnded))
		plane.refusal = connect.NewError(connect.CodeFailedPrecondition, errors.New("the job is still running"))
		said := requireError(t, runChange(t, plane.serve(t).URL, unreadInput{t}, "delete", jobID, "--yes", "--json", "--config", configPath), 4, "refused")
		requireSays(t, said, want)
		if state != stateCancelled {
			requireNextCommands(t, said, configPath, "tsune job show "+jobID)
		}
		if strings.Contains(said, "tsune job cancel") || strings.Contains(said, "runner") != (state == stateCancelled) {
			t.Errorf("the error about a %s job is %q", stateWord(state), said)
		}
	}
}

func TestTheQuestionNamesAnOpenPullRequest(t *testing.T) {
	for state, want := range map[tsunev1.PullRequestState]string{
		tsunev1.PullRequestState_PULL_REQUEST_STATE_OPEN:        "pull request #7 is still open",
		tsunev1.PullRequestState_PULL_REQUEST_STATE_UNSPECIFIED: "pull request #7 may still be open",
		tsunev1.PullRequestState_PULL_REQUEST_STATE_MERGED:      "",
		tsunev1.PullRequestState_PULL_REQUEST_STATE_CLOSED:      "",
	} {
		page := jobIn(jobID, statePRReady, inNeedsPerson)
		page.Job.PullRequest = &tsunev1.PullRequest{Number: 7, State: state}
		_, seen := runWithTerminal(t, answers{typed: "n\n", stdin: true, stderr: true}, jobArgs(changesOf(page).serve(t).URL, "delete", jobID)...)
		requireSays(t, seen, want)
		if want == "" && strings.Contains(seen, "pull request") {
			t.Errorf("%v: the question names a pull request that is not open:\n%s", state, seen)
		}
	}
}

func TestAChangeWhoseAnswerNobodyGetsSaysThatItWorked(t *testing.T) {
	_, configPath := otherFolder(t)
	for command, want := range map[string]string{"cancel": "is cancelled", "rerun": "runs again", "reply": "has the message, so do not send it again", "fork": "exists", "delete": "is deleted"} {
		for _, form := range textAndJSON {
			plane := changesOf(failedJob())
			args := slices.Concat([]string{command, jobID}, changes[command], []string{"--config", configPath}, form)
			var stderr bytes.Buffer
			code := Execute(t.Context(), jobArgs(plane.serve(t).URL, args...), unreadInput{t}, brokenPipe{}, &stderr, "test")
			id := map[bool]string{true: forkedJob, false: jobID}[command == "fork"]
			requireSays(t, stderr.String(), "the reader is gone", "the job "+id+" "+want)
			if code != 1 || strings.Contains(stderr.String(), "may have") {
				t.Errorf("job %s: exit code = %d and stderr %q, want 1 and no doubt", command, code, stderr.String())
			}
			plane.one(t)
		}
	}
}

func TestRerunSendsOnlyWhatAPersonGave(t *testing.T) {
	tokens, usd := new(int64(2000000)), new(2.5)
	for line, test := range map[string]struct {
		want *tsunev1.RerunJobRequest
		says []string
	}{
		"":                        {&tsunev1.RerunJobRequest{}, nil},
		"--from implement":        {&tsunev1.RerunJobRequest{FromStep: "implement"}, []string{"from implement"}},
		"--budget-tokens 2000000": {&tsunev1.RerunJobRequest{Budget: &tsunev1.Budget{Tokens: tokens}}, []string{"2M tokens. For dollars, the limit of the pipeline holds, if it has one"}},
		"--budget-usd 2.5":        {&tsunev1.RerunJobRequest{Budget: &tsunev1.Budget{Usd: usd}}, []string{"$2.50. For tokens, the limit of the pipeline holds, if it has one"}},
		"--budget-usd 2.5 --budget-tokens 2000000": {&tsunev1.RerunJobRequest{Budget: &tsunev1.Budget{Tokens: tokens, Usd: usd}}, []string{"2M tokens and $2.50"}},
		"--budget-usd 0":       {&tsunev1.RerunJobRequest{Budget: &tsunev1.Budget{Usd: new(0.0)}}, []string{"$0.00"}},
		"--budget-usd 0.001":   {&tsunev1.RerunJobRequest{Budget: &tsunev1.Budget{Usd: new(0.001)}}, []string{"now $0.001."}},
		"--budget-usd 0.00001": {&tsunev1.RerunJobRequest{Budget: &tsunev1.Budget{Usd: new(0.00001)}}, []string{"now less than $0.0001."}},
		"--budget-usd 1e300":   {&tsunev1.RerunJobRequest{Budget: &tsunev1.Budget{Usd: new(1e300)}}, []string{"now $1e+300."}},
	} {
		t.Run(line, func(t *testing.T) {
			plane := changesOf(failedJob())
			text := requireAnswer(t, runChange(t, plane.serve(t).URL, unreadInput{t}, append([]string{"rerun", jobID}, strings.Fields(line)...)...))
			test.want.JobId = jobID
			if asked := plane.one(t); !proto.Equal(asked, test.want) {
				t.Errorf("the server gets %v, want %v", asked, test.want)
			}
			requireSays(t, text, test.says...)
			if test.want.Budget != nil && test.want.Budget.Usd != nil && test.want.Budget.Tokens != nil && strings.Contains(text, "pipeline") {
				t.Errorf("the person gave both units:\n%s", text)
			}
		})
	}
	for _, wrong := range [][]string{{"--from", ""}, {"--budget-tokens", "-1"}, {"--budget-usd", "-1"}, {"--budget-usd", "NaN"}, {"--budget-usd", "Inf"}, {"--budget-tokens", "many"}, {"--budget-usd", ""}} {
		plane := changesOf(failedJob())
		requireError(t, runChange(t, plane.serve(t).URL, unreadInput{t}, append([]string{"rerun", jobID, "--json"}, wrong...)...), 2, "usage")
		if len(plane.asked()) != 0 {
			t.Errorf("rerun %q sends %v, want nothing", wrong, plane.asked())
		}
	}
}

func TestAReplySaysWhenTheJobReadsIt(t *testing.T) {
	for name, test := range map[string]struct {
		page *tsunev1.GetJobResponse
		says []string
	}{
		"a job that ended":   {failedJob(), []string{"runs again"}},
		"a job that runs":    {jobIn(jobID, stateRunning, inWorking), []string{"next run"}},
		"a job in the queue": {jobIn(jobID, stateQueued, inWorking), []string{"next run"}},
		"a job at a gate":    {atAGate(), []string{"next run", "still waits at the gate"}},
	} {
		t.Run(name, func(t *testing.T) {
			text := requireAnswer(t, runChange(t, changesOf(test.page).serve(t).URL, unreadInput{t}, "reply", jobID, "Use the other API"))
			requireSays(t, text, test.says...)
			if again := strings.Contains(text, "runs again"); again != (name == "a job that ended") {
				t.Errorf("the answer says that the job runs again: %t:\n%s", again, text)
			}
		})
	}
}

func TestOnlyAJobThatTheReplyStartedRunsAgainNow(t *testing.T) {
	for _, test := range []struct {
		before, after tsunev1.JobState
		again         bool
	}{
		{stateDone, stateQueued, true}, {statePRReady, stateQueued, true},
		{stateQueued, stateQueued, false}, {stateRunning, stateQueued, false}, {stateFailed, stateRunning, false}, {stateFailed, stateWaiting, false},
	} {
		plane := changesOf(jobIn(jobID, test.before, inWorking))
		plane.replied = test.after
		if said := requireAnswer(t, runChange(t, plane.serve(t).URL, unreadInput{t}, "reply", jobID, "Use the other API")); strings.Contains(said, "runs again now") != test.again {
			t.Errorf("from %s to %s: %q, want it to run again now: %t", stateWord(test.before), stateWord(test.after), said, test.again)
		}
	}
}

func textOf(t *testing.T, plane *changesPlane) string {
	t.Helper()
	switch asked := plane.one(t).(type) {
	case *tsunev1.ReplyJobRequest:
		return strings.TrimSpace(asked.Message)
	case *tsunev1.ForkJobRequest:
		return strings.TrimSpace(asked.Prompt)
	}
	t.Fatalf("the server gets %v, want a text", plane.asked())
	return ""
}

func TestTheTextOfAReplyAndOfAForkIsOnlyText(t *testing.T) {
	want := strings.TrimSpace(textLikeACommand)
	for name, args := range map[string][]string{
		"reply/stdin": {"reply", jobID, "-"}, "reply/an argument": {"reply", jobID, "--", textLikeACommand},
		"fork/stdin": {"fork", jobID, "-"}, "fork/an argument": {"fork", jobID, "--", textLikeACommand}, "fork/a file": {"fork", jobID, "--file", writeText(t, textLikeACommand)},
	} {
		t.Run(name, func(t *testing.T) {
			plane := changesOf(failedJob())
			stdin := io.Reader(unreadInput{t})
			if strings.HasSuffix(name, "stdin") {
				stdin = strings.NewReader(textLikeACommand)
			}
			requireAnswer(t, runChange(t, plane.serve(t).URL, stdin, args...))
			if got := textOf(t, plane); got != want {
				t.Errorf("the server gets %q, want %q", got, want)
			}
		})
	}
	plane := changesOf(failedJob())
	requireAnswer(t, runChange(t, plane.serve(t).URL, unreadInput{t}, "fork", jobID))
	if got := textOf(t, plane); got != "" {
		t.Errorf("a fork with no text sends %q, want nothing, which keeps the text of the first job", got)
	}
}

func TestATextThatIsMissingOrWrongChangesNothing(t *testing.T) {
	gone := t.TempDir() + "/gone.md"
	for name, test := range map[string]struct {
		stdin string
		args  []string
		says  string
	}{
		"reply/no text":           {"", []string{"reply", jobID}, "stdin"},
		"reply/an empty argument": {"", []string{"reply", jobID, " "}, "empty"},
		"reply/an empty stdin":    {"", []string{"reply", jobID, "-"}, "empty"},
		"reply/not UTF-8":         {"caf\xe9", []string{"reply", jobID, "-"}, "UTF-8"},
		"reply/too long":          {strings.Repeat("a", 4097), []string{"reply", jobID, "-"}, "4096"},
		"reply/much too long":     {strings.Repeat("a", maxCall+1), []string{"reply", jobID, "-"}, ""},
		"fork/an empty argument":  {"", []string{"fork", jobID, ""}, "empty"},
		"fork/an empty stdin":     {" \n", []string{"fork", jobID, "-"}, "empty"},
		"fork/an empty file":      {"", []string{"fork", jobID, "--file", os.DevNull}, "empty"},
		"fork/no such file":       {"", []string{"fork", jobID, "--file", gone}, "gone.md"},
		"fork/two arguments":      {"", []string{"fork", jobID, "Another", "way"}, "--file"},
		"fork/two texts":          {"", []string{"fork", jobID, "Another way", "--file", gone}, "--file"},
		"fork/not UTF-8":          {"caf\xe9", []string{"fork", jobID, "-"}, "UTF-8"},
		"fork/too long":           {strings.Repeat("a", maxCall), []string{"fork", jobID, "-"}, "1 MiB"},
		"fork/an empty key":       {"", []string{"fork", jobID, "--key", ""}, "key"},
	} {
		t.Run(name, func(t *testing.T) {
			plane := changesOf(failedJob())
			got := runChange(t, plane.serve(t).URL, strings.NewReader(test.stdin), append(test.args, "--json")...)
			requireSays(t, requireError(t, got, 2, "usage"), test.says)
			if len(plane.asked()) != 0 || len(got.stderr) > 2000 {
				t.Errorf("the server gets %d changes and stderr has %d bytes, want no change and no copy of the text", len(plane.asked()), len(got.stderr))
			}
		})
	}
	for command := range map[string]bool{"reply": true, "fork": true} {
		plane := changesOf(failedJob())
		requireInterruptWhileItReads(t, jobArgs(plane.serve(t).URL, command, jobID, "-", "--json")...)
		stdin := &endlessInput{}
		requireError(t, runChange(t, plane.serve(t).URL, stdin, command, jobID, "-", "--json"), 2, "usage")
		if len(plane.asked()) != 0 || stdin.read > 8*maxCall {
			t.Errorf("job %s sends %v after %d bytes, want nothing, and an end soon after the limit", command, plane.asked(), stdin.read)
		}
	}
}

func TestEachForkIsAJobOfItsOwnUnlessItHasAKey(t *testing.T) {
	plane := changesOf(failedJob())
	url := plane.serve(t).URL
	fork := func(args ...string) string {
		return requireAnswer(t, runChange(t, url, unreadInput{t}, append([]string{"fork", jobID}, args...)...))
	}
	requireSays(t, fork(), "Started "+forkedJob, "fork of "+jobID)
	fork()
	for _, asked := range plane.asked() {
		if key := asked.(*tsunev1.ForkJobRequest).Key; len(key) < 16 {
			t.Errorf("the key %q is easy to use twice, want a random one", key)
		}
	}
	if asked := plane.asked(); len(asked) != 2 || asked[0].(*tsunev1.ForkJobRequest).Key == asked[1].(*tsunev1.ForkJobRequest).Key {
		t.Errorf("two forks send %v, want two keys", asked)
	}
	requireSays(t, fork("--key", "another-way"), "Started "+forkedJob)
	again := fork("--key", "another-way")
	requireSays(t, again, "already", "key", forkedJob, jobID)
	if strings.Contains(again, "Started j_") {
		t.Errorf("the second fork with one key says %q, want it to say that it started nothing", again)
	}
}

func TestShowNamesTheCommandThatRunsAFailedJobAgain(t *testing.T) {
	_, configPath := otherFolder(t)
	text := requireAnswer(t, runChange(t, changesOf(failedJob()).serve(t).URL, unreadInput{t}, "show", jobID, "--config", configPath))
	requireNextCommands(t, text, configPath, "tsune job rerun "+jobID)
}

func TestAChangeNeedsAServerThatFindsAJobByItsID(t *testing.T) {
	for command, more := range changes {
		plane := changesOf(failedJob())
		real := clientRevision
		clientRevision = revision.Side{Revision: prefixesSince - 1, OldestAccepted: 1}
		old := plane.serve(t)
		clientRevision = real
		requireError(t, runChange(t, old.URL, unreadInput{t}, slices.Concat([]string{command, "5be2", "--json"}, more)...), 7, "revision")
		for _, call := range old.seen() {
			if call.path != getServerPath {
				t.Errorf("job %s calls %s on a server that is too old", command, call.path)
			}
		}
	}
}

func finishedJob(t *testing.T, plane *planetest.Plane, runner *planetest.Runner, job *tsunev1.Job) {
	t.Helper()
	runner.Complete(t, runner.Next(t).RunID, runnerv1.Completion{
		State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done."}, Change: &runnerv1.Change{BaseSHA: strings.Repeat("f", 40)},
	})
	plane.WaitForState(t, job.Id, stateDone)
}

func TestWhatASecondCallAnswersOnARealControlPlane(t *testing.T) {
	plane, _ := realPlane(t)
	runner := plane.NewRunner(t, "runner-1")
	run := func(args ...string) commandRun { return runAs(t, plane, plane.Operator, args...) }
	state := func(id string) string { return stateWord(plane.Job(t, id).Job.State) }

	queued := plane.StartJob(t, planetest.NewJob("cancelled"))
	requireSays(t, requireAnswer(t, run("cancel", queued.Id)), queued.Id, "cancelled")
	requireSays(t, requireError(t, run("cancel", queued.Id, "--json"), 4, "refused"), queued.Id)

	job := plane.StartJob(t, planetest.NewJob("finished"))
	requireSays(t, requireError(t, run("rerun", job.Id, "--json"), 4, "refused"), "running")
	requireSays(t, requireError(t, run("delete", job.Id, "--yes", "--json"), 4, "refused"), "tsune job cancel "+job.Id)
	requireSays(t, requireAnswer(t, run("reply", job.Id, "A note")), "next run")
	requireSays(t, requireError(t, run("reply", job.Id, strings.Repeat("a", 4097), "--json"), 2, "usage"), "4096")
	finishedJob(t, plane, runner, job)

	requireSays(t, requireError(t, run("rerun", job.Id, "--from", "gone", "--json"), 2, "usage"), "gone")
	forks := map[string]bool{}
	for range 2 {
		var answer tsunev1.ForkJobResponse
		if err := protojson.Unmarshal([]byte(requireAnswer(t, run("fork", job.Id, "Another way", "--key", "one", "--json"))), &answer); err != nil {
			t.Fatal(err)
		}
		forks[answer.Job.Id] = true
	}
	if len(forks) != 1 {
		t.Errorf("two forks with one key start %d jobs, want one", len(forks))
	}
	for id := range forks {
		requireAnswer(t, run("cancel", id))
	}

	requireAnswer(t, run("rerun", job.Id))
	requireError(t, run("rerun", job.Id, "--json"), 4, "refused")
	finishedJob(t, plane, runner, job)
	requireSays(t, requireAnswer(t, run("reply", job.Id, "Do it again")), "runs again")
	if got := state(job.Id); got != "queued" {
		t.Errorf("the job is %s after a reply, want it queued", got)
	}
	finishedJob(t, plane, runner, job)

	requireAnswer(t, run("delete", job.Id, "--yes"))
	requireSays(t, requireError(t, run("delete", job.Id, "--yes", "--json"), 3, "not_found"), job.Id)
}

func TestARerunWithOneLimitKeepsTheOtherOneOfThePipeline(t *testing.T) {
	plane := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(factory.Pipeline{
		Name: "default", Budget: &runnerv1.Budget{Tokens: new(int64(1000)), USD: new(5.0)}, Steps: []runnerv1.Step{{Name: "work", Run: "true"}},
	})})
	runner := plane.NewRunner(t, "runner-1")
	job := plane.StartJob(t, planetest.NewJob("limited"))
	finishedJob(t, plane, runner, job)
	for _, test := range []struct {
		flags  []string
		tokens int64
		usd    float64
		other  string
	}{
		{[]string{"--budget-usd", "9"}, 1000, 9, "For tokens"},
		{[]string{"--budget-tokens", "3000"}, 3000, 5, "For dollars"},
		{[]string{"--budget-tokens", "4000", "--budget-usd", "8"}, 4000, 8, ""},
	} {
		text := requireAnswer(t, runAs(t, plane, plane.Operator, append([]string{"rerun", job.Id}, test.flags...)...))
		if test.other != "" {
			requireSays(t, text, test.other+", the limit of the pipeline holds, if it has one")
		}
		run := runner.Next(t)
		if run.Budget == nil || run.Budget.Tokens == nil || run.Budget.USD == nil || *run.Budget.Tokens != test.tokens || *run.Budget.USD != test.usd {
			t.Errorf("after %q, the next run has a budget of %s, want %d tokens and $%v", test.flags, run.Budget, test.tokens, test.usd)
		}
		runner.Complete(t, run.RunID, planetest.Succeeded("Done."))
		plane.WaitForState(t, job.Id, stateDone)
	}
}

func TestDeleteRightAfterACancelOnARealControlPlane(t *testing.T) {
	plane, _ := realPlane(t)
	runner := plane.NewRunner(t, "runner-1")
	job := plane.StartJob(t, planetest.NewJob("stopped"))
	run := runner.Next(t)
	requireAnswer(t, runAs(t, plane, plane.Operator, "cancel", job.Id))
	requireSays(t, requireError(t, runAs(t, plane, plane.Operator, "delete", job.Id, "--yes", "--json"), 4, "refused"), "try again soon")
	runner.Complete(t, run.RunID, runnerv1.Completion{State: string(runs.Cancelled)})
	requireAnswer(t, runAs(t, plane, plane.Operator, "delete", job.Id, "--yes"))
}

func TestAPersonWhoOnlyReadsChangesNoJob(t *testing.T) {
	plane, github := realPlane(t)
	github.SetPermission(planetest.Repository, "2", forge.PermissionRead)
	open, hidden := startIn(t, plane, planetest.Repository), startIn(t, plane, hiddenRepository)
	member := plane.TokenOf(t, plane.NewTeam(t).Member, identity.ScopeRun)
	for command, more := range changes {
		for id, want := range map[string]struct {
			exit int
			kind string
		}{open.Id: {6, "not_allowed"}, hidden.Id: {3, "not_found"}} {
			if command == "cancel" && id == open.Id {
				continue
			}
			got := runAs(t, plane, member, slices.Concat([]string{command, id, "--json"}, more)...)
			if said := requireError(t, got, want.exit, want.kind); strings.Contains(said, hiddenRepository) {
				t.Errorf("job %s names a hidden repository: %s", command, said)
			}
		}
	}
	for _, id := range []string{open.Id, hidden.Id} {
		if got := plane.Job(t, id); got.Job.State != stateQueued {
			t.Errorf("job %s is %v, want it queued", id, got.Job.State)
		}
	}
}

func TestTheHelpOfAChangeSaysWhatASecondCallAndAnEmptyFlagDo(t *testing.T) {
	for name, want := range map[string][]string{
		"reply":  {"A second call sends the message a second time", "4096 bytes"},
		"fork":   {"keeps the pipeline, the inputs, the budget and the agent options", "use the web app", "must give --key"},
		"rerun":  {"the limit of the pipeline holds for the other unit, if it has one"},
		"delete": {"Only an admin", "asks first", "whose pull request waits for a person", "saved patch can be the only copy of the change", "Insights", "daily budget", "whole ID"},
	} {
		t.Run(name, func(t *testing.T) {
			help := requireAnswer(t, runCommand(t, "job", name, "--help"))
			requireSays(t, strings.Join(strings.Fields(help), " "), want...)
		})
	}
}
