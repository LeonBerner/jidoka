package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/terminaltest"
)

const (
	jobID    = "j_5be2d863b6ca1daf"
	otherJob = "j_c0ffee0123456789"
	lastRun  = "run_4a7d1ed414474e40"
	firstRun = "run_0cc175b9c0f1b6a8"
	eventsAt = 128
)

var (
	idPrefix  = regexp.MustCompile(`^j_[0-9a-f]{4,}$`)
	startedAt = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
)

type jobsPlane struct {
	tsunev1connect.UnimplementedJobServiceHandler
	jobs   []*tsunev1.GetJobResponse
	events map[string][]*tsunev1.RunEvent

	ignoresPrefix bool
	pageOf        int
	beforePage    func(ctx context.Context, run string, page int) error

	mu    sync.Mutex
	pages int
}

type runsPlane struct {
	tsunev1connect.UnimplementedRunServiceHandler
	*jobsPlane
}

func (p *jobsPlane) serve(t *testing.T) *recordingServer {
	t.Helper()
	mux := onlyServerService(atRevision(clientRevision))
	jobs, jobHandler := tsunev1connect.NewJobServiceHandler(p)
	runs, runHandler := tsunev1connect.NewRunServiceHandler(runsPlane{jobsPlane: p})
	for path, handler := range map[string]http.Handler{jobs: jobHandler, runs: runHandler} {
		mux.Handle("/api"+path, http.StripPrefix("/api", handler))
	}
	return recordCalls(t, mux)
}

func (p *jobsPlane) run(t *testing.T, args ...string) commandRun {
	t.Helper()
	return runJob(t, p.serve(t).URL, args...)
}

func runJob(t *testing.T, url string, args ...string) commandRun {
	t.Helper()
	return runCommand(t, jobArgs(url, args...)...)
}

func jobArgs(url string, args ...string) []string {
	return slices.Concat([]string{"job"}, args, []string{"--url", url, "--token", secretToken})
}

func requireAnswer(t *testing.T, got commandRun) string {
	t.Helper()
	if got.code != 0 || got.stderr != "" {
		t.Fatalf("got %+v, want exit code 0 and nothing on stderr", got)
	}
	return got.stdout
}

func requireNote(t *testing.T, got commandRun, stdout string, says ...string) {
	t.Helper()
	requireNoControls(t, got.stderr)
	if got.code != 0 || got.stdout != stdout || got.stderr == "" || strings.HasPrefix(got.stderr, "tsune: ") {
		t.Fatalf("got %+v, want exit code 0, %q on stdout and a note on stderr", got, stdout)
	}
	for _, word := range says {
		if !strings.Contains(got.stderr, word) {
			t.Errorf("the note is %q, want %q in it", got.stderr, word)
		}
	}
}

func isEnded(state tsunev1.JobState) bool {
	return !slices.Contains([]tsunev1.JobState{stateQueued, stateRunning, stateWaiting, statePRReady}, state)
}

func (p *jobsPlane) ListJobs(_ context.Context, request *connect.Request[tsunev1.ListJobsRequest]) (*connect.Response[tsunev1.ListJobsResponse], error) {
	msg := request.Msg
	if msg.IdPrefix != "" && !idPrefix.MatchString(msg.IdPrefix) || max(msg.Limit, msg.DoneLimit) > 200 || min(msg.Limit, msg.DoneLimit, msg.Offset) < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("a field of ListJobs is not valid"))
	}
	var active, ended []*tsunev1.Job
	answer := &tsunev1.ListJobsResponse{Counts: &tsunev1.JobCounts{}, Sources: []string{"api"}}
	for _, page := range p.jobs {
		job := page.Job
		if msg.Repository != "" && job.Repository != msg.Repository || msg.Source != "" && job.Source != msg.Source {
			continue
		}
		if job.Group == inNeedsPerson {
			answer.Counts.NeedsPerson++
		}
		if len(msg.States) > 0 && !slices.Contains(msg.States, job.State) || !p.ignoresPrefix && !strings.HasPrefix(job.Id, msg.IdPrefix) {
			continue
		}
		if isEnded(job.State) {
			ended = append(ended, job)
		} else {
			active = append(active, job)
		}
	}
	answer.Total = int32(len(active) + len(ended))
	if msg.View == tsunev1.JobListView_JOB_LIST_VIEW_BOARD {
		slices.Reverse(ended)
		limit, total := cmp.Or(msg.DoneLimit, 20), int32(len(ended))
		answer.Limit, answer.DoneLimit, answer.DoneTotal, answer.HasMore = limit, &limit, &total, total > limit
		answer.Jobs = slices.Concat(active, ended[:min(limit, total)])
		return connect.NewResponse(answer), nil
	}
	all := slices.Concat(active, ended)
	slices.SortStableFunc(all, func(a, b *tsunev1.Job) int { return b.CreatedAt.AsTime().Compare(a.CreatedAt.AsTime()) })
	answer.Limit, answer.Offset = cmp.Or(msg.Limit, 200), msg.Offset
	from := min(msg.Offset, answer.Total)
	to := min(from+answer.Limit, answer.Total)
	answer.Jobs, answer.HasMore = all[from:to], to < answer.Total
	return connect.NewResponse(answer), nil
}

func (p *jobsPlane) find(id string) (*tsunev1.GetJobResponse, error) {
	for _, page := range p.jobs {
		if page.Job.Id == id {
			return page, nil
		}
	}
	return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("job %q not found", id))
}

func (p *jobsPlane) GetJob(_ context.Context, request *connect.Request[tsunev1.GetJobRequest]) (*connect.Response[tsunev1.GetJobResponse], error) {
	page, err := p.find(request.Msg.JobId)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(page), nil
}

func (p runsPlane) hasRun(id string) error {
	for _, page := range p.jobs {
		if slices.ContainsFunc(page.Runs, func(run *tsunev1.Run) bool { return run.Id == id }) {
			return nil
		}
	}
	return connect.NewError(connect.CodeNotFound, fmt.Errorf("run %q not found", id))
}

func (p runsPlane) ListRunEvents(ctx context.Context, request *connect.Request[tsunev1.ListRunEventsRequest]) (*connect.Response[tsunev1.ListRunEventsResponse], error) {
	run, after := request.Msg.RunId, request.Msg.AfterCursor
	if err := p.hasRun(run); err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.pages++
	page := p.pages
	p.mu.Unlock()
	if p.beforePage != nil {
		if err := p.beforePage(ctx, run, page); err != nil {
			return nil, err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return connect.NewResponse(eventsAfter(p.events[run], after, cmp.Or(p.pageOf, eventsAt))), nil
}

func eventsAfter(events []*tsunev1.RunEvent, after int64, most int) *tsunev1.ListRunEventsResponse {
	answer := &tsunev1.ListRunEventsResponse{NextCursor: after}
	for _, event := range events {
		if event.Sequence > after && len(answer.Events) < most {
			answer.Events, answer.NextCursor = append(answer.Events, event), event.Sequence
		}
	}
	return answer
}

func (p *jobsPlane) write(run string, events ...*tsunev1.RunEvent) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events[run] = numbered(append(p.events[run], events...)...)
}

func numbered(events ...*tsunev1.RunEvent) []*tsunev1.RunEvent {
	for i, event := range events {
		event.Sequence = int64(i + 1)
	}
	return events
}

func stepStarts(name string) *tsunev1.RunEvent {
	return &tsunev1.RunEvent{Type: "step.started", Message: "name=" + name, Time: timestamppb.New(startedAt)}
}

func outputs(text string) *tsunev1.RunEvent {
	return &tsunev1.RunEvent{Type: "process.output", Stream: "stdout", Data: []byte(text), Time: timestamppb.New(startedAt)}
}

const (
	stateQueued    = tsunev1.JobState_JOB_STATE_QUEUED
	stateRunning   = tsunev1.JobState_JOB_STATE_RUNNING
	stateWaiting   = tsunev1.JobState_JOB_STATE_WAITING
	statePRReady   = tsunev1.JobState_JOB_STATE_PR_READY
	stateDone      = tsunev1.JobState_JOB_STATE_DONE
	stateFailed    = tsunev1.JobState_JOB_STATE_FAILED
	stateCancelled = tsunev1.JobState_JOB_STATE_CANCELLED

	inNeedsPerson = tsunev1.JobGroup_JOB_GROUP_NEEDS_PERSON
	inFailed      = tsunev1.JobGroup_JOB_GROUP_FAILED
	inWorking     = tsunev1.JobGroup_JOB_GROUP_WORKING
	inEnded       = tsunev1.JobGroup_JOB_GROUP_ENDED
)

func jobIn(id string, state tsunev1.JobState, group tsunev1.JobGroup) *tsunev1.GetJobResponse {
	return &tsunev1.GetJobResponse{
		Job: &tsunev1.Job{
			Id: id, Title: "Add a retry", State: state, Group: group, Repository: "owner/repo", Pipeline: "default",
			Source: "api", CreatedBy: "ana", CreatedAt: timestamppb.New(startedAt), UpdatedAt: timestamppb.New(startedAt.Add(time.Hour)),
		},
		Figures: &tsunev1.JobFigures{},
	}
}

func runIn(id string, state tsunev1.RunState) *tsunev1.Run {
	return &tsunev1.Run{Id: id, State: state, Runner: "build-box", StartedAt: timestamppb.New(startedAt)}
}

func jobThatRan(events ...*tsunev1.RunEvent) *jobsPlane {
	page := jobIn(jobID, stateDone, inEnded)
	page.Runs = []*tsunev1.Run{runIn(lastRun, tsunev1.RunState_RUN_STATE_SUCCEEDED)}
	return &jobsPlane{jobs: []*tsunev1.GetJobResponse{page}, events: map[string][]*tsunev1.RunEvent{lastRun: numbered(events...)}}
}

type terminalSize struct{ columns, rows uint16 }

func runOnTerminal(t *testing.T, size terminalSize, args ...string) (code int, seen string) {
	t.Helper()
	screen, terminal := terminaltest.Open(t)
	// Fd makes the file block, and on macOS a file that does not block loses its output at the close.
	setTerminalSize(t, terminal.Fd(), size)
	read := make(chan string)
	go func() {
		body, _ := io.ReadAll(screen)
		read <- string(body)
	}()
	var stderr bytes.Buffer
	code = Execute(t.Context(), args, strings.NewReader(""), terminal, &stderr, "test")
	if err := terminal.Close(); err != nil {
		t.Fatal(err)
	}
	if code != 0 {
		t.Errorf("tsune %q exits %d on a terminal, stderr = %q", args, code, stderr.String())
	}
	return code, strings.ReplaceAll(<-read, "\r\n", "\n")
}
