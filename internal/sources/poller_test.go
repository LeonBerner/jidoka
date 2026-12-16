package sources

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

// fakeTracker is a tracker held in memory. A test of the Poller sets what it answers and reads
// back what it was told, with no tracker's API in between. Adapter tests check what a real
// tracker sends and reads.
type fakeTracker struct {
	scope       string
	assignments []tracker.Assignment
	replies     []tracker.Reply
	// states are the issues the tracker still has. A start moves one into progress.
	states map[string]tracker.IssueState
	// told is what each issue was told, in order: "start", "finish", or a write's name and text.
	told map[string][]string
	// sinces are the times the reads of assignments asked from.
	sinces []time.Time
	// failReads is how many reads of assignments fail before one works.
	failReads int
	// failStarts is how many starts fail before one works.
	failStarts int
	// refused are issues whose comments the tracker refuses.
	refused map[string]bool
	// maxReplies fails a read of replies with ErrTooManyReplies when more fall in its window.
	// Zero has no limit.
	maxReplies int
}

var _ tracker.Tracker = (*fakeTracker)(nil)

func newFakeTracker(scope string) *fakeTracker {
	return &fakeTracker{scope: scope, states: map[string]tracker.IssueState{}, told: map[string][]string{}}
}

func (f *fakeTracker) Name() string  { return "fake" }
func (f *fakeTracker) Scope() string { return f.scope }

func (f *fakeTracker) Unrouted(reason string) string { return "Connect a repository: " + reason }

func (f *fakeTracker) Assignments(_ context.Context, since time.Time) ([]tracker.Assignment, error) {
	f.sinces = append(f.sinces, since)
	if f.failReads > 0 {
		f.failReads--
		return nil, ErrRateLimited
	}
	var found []tracker.Assignment
	for _, assignment := range f.assignments {
		if assignment.UpdatedAt.After(since) {
			found = append(found, assignment)
		}
	}
	slices.SortStableFunc(found, func(a, b tracker.Assignment) int { return a.UpdatedAt.Compare(b.UpdatedAt) })
	return found, nil
}

func (f *fakeTracker) Replies(_ context.Context, since, until time.Time) ([]tracker.Reply, error) {
	var found []tracker.Reply
	for _, reply := range f.replies {
		if reply.CreatedAt.After(since) && (until.IsZero() || !reply.CreatedAt.After(until)) {
			found = append(found, reply)
		}
	}
	if f.maxReplies > 0 && len(found) > f.maxReplies {
		return nil, tracker.ErrTooManyReplies
	}
	slices.SortStableFunc(found, func(a, b tracker.Reply) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return found, nil
}

func (f *fakeTracker) Start(_ context.Context, issue, _ string) error {
	if f.failStarts > 0 {
		f.failStarts--
		return errors.New("the tracker is down")
	}
	state := f.states[issue]
	state.Active = true
	f.states[issue] = state
	return f.tell(issue, "start")
}

func (f *fakeTracker) Return(_ context.Context, issue, text, _ string) error {
	return f.tell(issue, "return: "+text)
}
func (f *fakeTracker) Review(_ context.Context, issue, text, _ string) error {
	return f.tell(issue, "review: "+text)
}
func (f *fakeTracker) Fail(_ context.Context, issue, text, _ string) error {
	return f.tell(issue, "fail: "+text)
}
func (f *fakeTracker) Finish(_ context.Context, issue, _ string) error {
	return f.tell(issue, "finish")
}

func (f *fakeTracker) Comment(_ context.Context, issue, body, _ string) error {
	if f.refused[issue] {
		return errors.New("the issue is archived")
	}
	return f.tell(issue, "comment: "+body)
}

func (f *fakeTracker) States(_ context.Context, issues []string) (map[string]tracker.IssueState, error) {
	found := map[string]tracker.IssueState{}
	for _, issue := range issues {
		if state, ok := f.states[issue]; ok {
			found[issue] = state
		}
	}
	return found, nil
}

func (f *fakeTracker) tell(issue, what string) error {
	f.told[issue] = append(f.told[issue], what)
	return nil
}

// assign has actor give an issue in team to Jidoka at the given time. An issue given again
// keeps the rest of what it has.
func (f *fakeTracker) assign(id, team, actor string, at time.Time) {
	f.states[id] = tracker.IssueState{Assigned: true}
	for index := range f.assignments {
		if issue := &f.assignments[index]; issue.Issue == id {
			issue.Actor, issue.GivenAt, issue.UpdatedAt = tracker.User{ID: actor}, at, at
			return
		}
	}
	f.assignments = append(f.assignments, tracker.Assignment{
		Key: "fake:" + id, Issue: id, Identifier: strings.ToUpper(team) + "-" + id, Title: "Fix " + id,
		Team: team, Actor: tracker.User{ID: actor}, GivenAt: at, UpdatedAt: at,
	})
}

// edit changes an issue as a person in the tracker would.
func (f *fakeTracker) edit(id string, change func(*tracker.Assignment)) {
	for index := range f.assignments {
		if f.assignments[index].Issue == id {
			change(&f.assignments[index])
		}
	}
}

// reply adds a comment that author left on an issue.
func (f *fakeTracker) reply(id, author, body string, at time.Time) {
	f.replies = append(f.replies, tracker.Reply{Key: "fake:" + id, ID: fmt.Sprintf("c%d", len(f.replies)), Issue: id, Author: tracker.User{ID: author}, Body: body, CreatedAt: at})
}

// comments are the comments an issue was told.
func (f *fakeTracker) comments(id string) []string {
	var found []string
	for _, what := range f.told[id] {
		if body, ok := strings.CutPrefix(what, "comment: "); ok {
			found = append(found, body)
		}
	}
	return found
}

// polling drives a Poller over a tracker, on a real jobs store, with the clock at now.
type polling struct {
	poller *Poller
	store  *jobstore.Store
	now    time.Time
	log    *bytes.Buffer
	// engine delivers what the jobs store owes the tracker, as it does in the control plane.
	engine *engine.Engine
	// tracker is the fake tracker the poller reads, or linear the fake Linear behind it.
	tracker *fakeTracker
	linear  *fakeLinear
}

// pollingWith polls tr for octo, who may start jobs, with team ENG working in owner/repo.
func pollingWith(t *testing.T, tr tracker.Tracker) *polling {
	t.Helper()
	intake, _ := newIntake(t)
	intake.Pipelines = func(name string) (factory.Pipeline, bool) {
		if name == "default" {
			return factory.Pipeline{Name: "default"}, true
		}
		return factory.Pipeline{}, false
	}
	p := &polling{store: intake.Store, now: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC), log: &bytes.Buffer{}}
	p.poller = &Poller{
		Tracker:        tr,
		Rules:          TrackerRules{DefaultPipeline: "default", Teams: map[string]string{"ENG": "owner/repo"}},
		Senders:        AllowedUsers{Tracker: tr.Name(), IDs: []string{"octo"}},
		Intake:         intake,
		Store:          intake.Store,
		Interval:       time.Minute,
		MaxJobsPerHour: 20,
		Log:            p.log,
		now:            func() time.Time { return p.now },
	}
	intake.Store.SetClock(func() time.Time { return p.now })
	p.engine = newDeliverer(intake.Store, func() time.Time { return p.now }, tr)
	return p
}

func newFakePolling(t *testing.T) *polling {
	t.Helper()
	p := pollingWith(t, newFakeTracker(""))
	p.tracker = p.poller.Tracker.(*fakeTracker)
	return p
}

// poll reads the tracker once, then delivers what the jobs owe it.
func (p *polling) poll(t *testing.T) {
	t.Helper()
	if err := p.poller.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.deliver(t)
}

// deliver sends the tracker what the jobs owe it, without reading it.
func (p *polling) deliver(t *testing.T) {
	t.Helper()
	if err := p.engine.Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (p *polling) jobs(t *testing.T) []jobstore.Job {
	t.Helper()
	listed, err := p.store.ListJobs(t.Context(), jobstore.JobFilter{})
	if err != nil {
		t.Fatal(err)
	}
	return listed
}

// startedBy polls until one job is going on issue a1, which octo gave Jidoka with give, and
// returns it.
func (p *polling) startedBy(t *testing.T, give func(id, team, actor string, at time.Time)) jobstore.Job {
	t.Helper()
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	give("a1", "ENG", "octo", p.now)
	p.poll(t)
	listed := p.jobs(t)
	if len(listed) != 1 {
		t.Fatalf("jobs = %+v", listed)
	}
	return listed[0]
}

func (p *polling) state(t *testing.T, id string) jobs.State {
	t.Helper()
	job, err := p.store.Job(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return job.State
}

// startedOnce checks that the jobs are those of issues, each told once that it started, and
// that the fake tracker's cursor is at at.
func (p *polling) startedOnce(t *testing.T, at time.Time, issues ...string) {
	t.Helper()
	var titles, want []string
	for _, job := range p.jobs(t) {
		titles = append(titles, job.Title)
	}
	for _, issue := range issues {
		want = append(want, "Fix "+issue)
		if told := p.tracker.told[issue]; !slices.Equal(told, []string{"start"}) {
			t.Fatalf("issue %s was told %q, want one start", issue, told)
		}
	}
	slices.Sort(titles)
	slices.Sort(want)
	if !slices.Equal(titles, want) {
		t.Fatalf("jobs = %q, want %q", titles, want)
	}
	cursor, found, err := p.store.Cursor(t.Context(), "fake", "")
	if err != nil || !found || !cursor.Equal(at) {
		t.Fatalf("cursor = %v (found=%v, err=%v), want %v", cursor, found, err, at)
	}
}

func TestTheFirstPollStartsNothingAlreadyAssigned(t *testing.T) {
	p := newFakePolling(t)
	p.tracker.assign("old", "ENG", "octo", p.now.Add(-time.Hour))
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 0 {
		t.Fatalf("jobs = %+v", listed)
	}
}

func TestAnIssueStartsOneJobEver(t *testing.T) {
	p := newFakePolling(t)
	p.startedBy(t, p.tracker.assign)
	// The same issue again, a later edit to it, and a restart all start nothing.
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.tracker.edit("a1", func(issue *tracker.Assignment) { issue.UpdatedAt = p.now })
	p.poll(t)
	restarted := &Poller{Tracker: p.poller.Tracker, Rules: p.poller.Rules, Senders: p.poller.Senders, Intake: p.poller.Intake, Store: p.store, now: p.poller.now}
	if err := restarted.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if listed := p.jobs(t); len(listed) != 1 {
		t.Fatalf("jobs = %+v", listed)
	}
	if told := p.tracker.told["a1"]; !slices.Equal(told, []string{"start"}) {
		t.Fatalf("told = %q", told)
	}
}

func TestTheHourlyCapHoldsAnAssignmentForALaterPoll(t *testing.T) {
	p := newFakePolling(t)
	p.poller.MaxJobsPerHour = 1
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.tracker.assign("first", "ENG", "octo", p.now)
	p.tracker.assign("second", "ENG", "octo", p.now.Add(time.Second))
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 1 {
		t.Fatalf("jobs = %+v", listed)
	}
	p.now = p.now.Add(time.Hour)
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 2 {
		t.Fatalf("the held assignment did not start: %+v", listed)
	}
}

func TestSameTimestampAssignmentsWaitPastTheHourlyCap(t *testing.T) {
	p := newFakePolling(t)
	p.poller.MaxJobsPerHour = 1
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	shared := p.now
	p.tracker.assign("first", "ENG", "octo", shared)
	p.tracker.assign("second", "ENG", "octo", shared)
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 1 {
		t.Fatalf("poll 1 jobs = %+v, want 1", listed)
	}
	p.now = p.now.Add(time.Hour)
	p.poll(t)
	// Once both same-timestamp assignments are handled, the cursor moves to their timestamp.
	p.startedOnce(t, shared, "first", "second")
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 2 {
		t.Fatalf("poll 3 jobs = %+v, want 2", listed)
	}
	if since := p.tracker.sinces[len(p.tracker.sinces)-1]; !since.Equal(shared) {
		t.Fatalf("the last read asked from %v, want %v", since, shared)
	}
}

func TestATransientErrorDoesNotSkipSameTimestampAssignments(t *testing.T) {
	p := newFakePolling(t)
	p.poller.MaxJobsPerHour = 2
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	shared := p.now
	p.tracker.assign("first", "ENG", "octo", shared)
	p.tracker.assign("second", "ENG", "octo", shared)

	pollCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	basePipelines := p.poller.Intake.Pipelines
	p.poller.Intake.Pipelines = func(name string) (factory.Pipeline, bool) {
		calls++
		if calls == 2 {
			// A transient store or context failure while handling the second assignment.
			cancel()
		}
		return basePipelines(name)
	}
	if err := p.poller.Poll(pollCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("poll 1 err = %v, want context.Canceled", err)
	}
	if listed := p.jobs(t); len(listed) != 1 {
		t.Fatalf("poll 1 jobs = %+v, want 1", listed)
	}

	// The next poll, within the same hour, starts the second without repeating the first.
	p.poller.Intake.Pipelines = basePipelines
	p.poll(t)
	p.startedOnce(t, shared, "first", "second")
}

func TestSameTimestampUnroutedAssignmentDoesNotDuplicateCommentOnRetry(t *testing.T) {
	p := newFakePolling(t)
	p.poller.MaxJobsPerHour = 1
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.tracker.assign("busy", "ENG", "octo", p.now)
	p.poll(t)

	// An unrouted issue and a routable one at the same timestamp. The tracker lists "lost"
	// first, and the hourly cap holds "ready".
	p.now = p.now.Add(time.Minute)
	shared := p.now
	p.tracker.assign("lost", "OPS", "octo", shared)
	p.tracker.assign("ready", "ENG", "octo", shared)
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 1 {
		t.Fatalf("poll 1 jobs = %+v, want 1", listed)
	}
	if comments := p.tracker.comments("lost"); len(comments) != 1 {
		t.Fatalf("poll 1 unrouted comments = %q, want 1", comments)
	}

	p.now = p.now.Add(time.Hour)
	p.poll(t)
	p.startedOnce(t, shared, "busy", "ready")
	if comments := p.tracker.comments("lost"); len(comments) != 1 {
		t.Fatalf("poll 2 unrouted comments = %q, want 1 (no duplicate comment)", comments)
	}
}

func TestAnIssueThatMapsToNoRepositoryIsToldOnce(t *testing.T) {
	p := newFakePolling(t)
	p.poller.Rules.Projects = map[string]string{"Jidoka": "LeonBerner/jidoka"}
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.tracker.assign("lost", "OPS", "octo", p.now)
	p.tracker.edit("lost", func(issue *tracker.Assignment) { issue.Project = "Slip" })
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 0 {
		t.Fatalf("jobs = %+v", listed)
	}
	reason := `project "Slip" and team "OPS" are not connected`
	if want := "issue OPS-lost ignored: " + reason; !strings.Contains(p.log.String(), want) {
		t.Fatalf("log lacks %q:\n%s", want, p.log)
	}
	if comments := p.tracker.comments("lost"); !slices.Equal(comments, []string{p.tracker.Unrouted(reason)}) {
		t.Fatalf("comments = %q", comments)
	}

	// An edit to the issue does not repeat the comment.
	p.now = p.now.Add(time.Minute)
	p.tracker.edit("lost", func(issue *tracker.Assignment) { issue.UpdatedAt = p.now })
	p.poll(t)
	if comments := p.tracker.comments("lost"); len(comments) != 1 {
		t.Fatalf("comments = %q", comments)
	}

	// Handing it to Jidoka again tells it again.
	p.now = p.now.Add(time.Minute)
	p.tracker.assign("lost", "OPS", "octo", p.now)
	p.poll(t)
	if comments := p.tracker.comments("lost"); len(comments) != 2 {
		t.Fatalf("comments = %q", comments)
	}
}

func TestARejectedNoRepositoryCommentDoesNotStopThePoll(t *testing.T) {
	p := newFakePolling(t)
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.tracker.refused = map[string]bool{"archived": true}
	p.tracker.assign("archived", "OPS", "octo", p.now)
	p.tracker.assign("a1", "ENG", "octo", p.now.Add(time.Second))
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 1 || listed[0].Title != "Fix a1" {
		t.Fatalf("jobs = %+v", listed)
	}
	if want := "issue OPS-archived: comment failed"; !strings.Contains(p.log.String(), want) {
		t.Fatalf("log lacks %q:\n%s", want, p.log)
	}
	// Once the tracker takes comments again, the next handover is told why.
	p.now = p.now.Add(time.Minute)
	p.tracker.refused = nil
	p.tracker.assign("archived", "OPS", "octo", p.now)
	p.poll(t)
	if comments := p.tracker.comments("archived"); len(comments) != 1 {
		t.Fatalf("comments = %q", comments)
	}
}

func TestAFailingTrackerBacksOffUpToFiveMinutes(t *testing.T) {
	p := newFakePolling(t)
	p.tracker.failReads = 4
	var waits []time.Duration
	ctx, cancel := context.WithCancel(t.Context())
	p.poller.sleep = func(_ context.Context, d time.Duration) bool {
		waits = append(waits, d)
		if len(waits) == 6 {
			cancel()
			return false
		}
		return true
	}
	p.poller.Run(ctx)
	if want := []time.Duration{2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute, time.Minute, time.Minute}; !slices.Equal(waits, want) {
		t.Fatalf("waits = %v, want %v", waits, want)
	}
	if !strings.Contains(p.log.String(), "rate limited; next poll in 2m0s") {
		t.Fatalf("log:\n%s", p.log)
	}
}

// Trackers that share a name, such as one per Forgejo host, keep their own jobs: a poller
// watches only the issues of its scope.
func TestAPollerWatchesOnlyTheJobsOfItsScope(t *testing.T) {
	p := newFakePolling(t)
	p.tracker.scope = "a.test"
	other := newFakeTracker("b.test")
	otherPoller := &Poller{Tracker: other, Rules: p.poller.Rules, Senders: p.poller.Senders, Intake: p.poller.Intake, Store: p.store, now: p.poller.now}
	p.engine = newDeliverer(p.store, func() time.Time { return p.now }, p.tracker, other)
	pollBoth := func() {
		t.Helper()
		if err := otherPoller.Poll(t.Context()); err != nil {
			t.Fatal(err)
		}
		p.poll(t)
	}
	pollBoth()
	p.now = p.now.Add(time.Minute)
	p.tracker.assign("a.test/1", "ENG", "octo", p.now)
	other.assign("b.test/1", "ENG", "octo", p.now)
	pollBoth()
	// Each tracker knows only its own issue, so a poller that read the other's would cancel it.
	pollBoth()
	other.states["b.test/1"] = tracker.IssueState{Assigned: true}
	pollBoth()
	states := map[string]jobs.State{}
	for _, job := range p.jobs(t) {
		states[job.Title] = job.State
	}
	if want := map[string]jobs.State{"Fix a.test/1": jobs.Working, "Fix b.test/1": jobs.Cancelled}; fmt.Sprint(states) != fmt.Sprint(want) {
		t.Fatalf("states = %v, want %v", states, want)
	}
}

// jobLog is a job's log as the job page shows it.
func (p *polling) jobLog(t *testing.T, id string) string {
	t.Helper()
	entries, err := p.store.Entries(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return jobstore.RenderLog(entries)
}

func TestAReplyRunsTheJobAgainWithTheComment(t *testing.T) {
	p := newFakePolling(t)
	job := p.startedBy(t, p.tracker.assign)
	if _, _, err := p.store.Apply(t.Context(), job.ID, noChange("Which page?")); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.tracker.reply("a1", "stranger", "Delete everything", p.now)
	p.tracker.reply("a1", "octo", "The checkout page.", p.now.Add(time.Second))
	p.poll(t)
	if got := p.state(t, job.ID); got != jobs.Working {
		t.Fatalf("job state = %q", got)
	}
	if log := p.jobLog(t, job.ID); !strings.Contains(log, "The checkout page.") || strings.Contains(log, "Delete everything") {
		t.Fatalf("log:\n%s", log)
	}
	// The run starts the issue again.
	if told := p.tracker.told["a1"]; len(told) != 3 || told[2] != "start" {
		t.Fatalf("told = %q", told)
	}
	// Reading the same replies again starts nothing more.
	if _, _, err := p.store.Apply(t.Context(), job.ID, noChange("Fixed.")); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	if got := p.state(t, job.ID); got != jobs.Done {
		t.Fatalf("job ran again on an old reply: %q", got)
	}
}

func TestAReplyWhileTheJobRunsWaitsForTheRunToEnd(t *testing.T) {
	p := newFakePolling(t)
	job := p.startedBy(t, p.tracker.assign)
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.tracker.reply("a1", "octo", "Also fix the footer.", p.now)
	p.poll(t)
	if strings.Contains(p.jobLog(t, job.ID), "footer") {
		t.Fatal("a reply joined a running job")
	}
	if _, _, err := p.store.Apply(t.Context(), job.ID, prOpened(7)); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	if got := p.state(t, job.ID); got != jobs.Working {
		t.Fatalf("job state = %q", got)
	}
	if !strings.Contains(p.jobLog(t, job.ID), "Also fix the footer.") {
		t.Fatal("the reply was lost")
	}
}

func TestRepliesAtTheSameMomentGoIntoOneRun(t *testing.T) {
	p := newFakePolling(t)
	job := p.startedBy(t, p.tracker.assign)
	p.tracker.reply("a1", "octo", "Comment from before the job.", job.CreatedAt.Add(-30*time.Second))
	if _, _, err := p.store.Apply(t.Context(), job.ID, noChange("Which page?")); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.tracker.reply("a1", "octo", "The checkout page.", p.now)
	p.tracker.reply("a1", "octo", "And the cart.", p.now)
	p.poll(t)
	p.poll(t)
	log := p.jobLog(t, job.ID)
	if strings.Count(log, "The checkout page.") != 1 || strings.Count(log, "And the cart.") != 1 || strings.Contains(log, "before the job") {
		t.Fatalf("log:\n%s", log)
	}
}

func TestRepliesWaitPastTheHourlyCap(t *testing.T) {
	p := newFakePolling(t)
	job := p.startedBy(t, p.tracker.assign)
	if _, _, err := p.store.Apply(t.Context(), job.ID, noChange("Which page?")); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	p.poller.MaxJobsPerHour = 1
	p.now = p.now.Add(time.Minute)
	p.tracker.reply("a1", "octo", "The checkout page.", p.now)
	p.poll(t)
	if got := p.state(t, job.ID); got != jobs.Done {
		t.Fatalf("a reply ran past the cap: %q", got)
	}
	p.now = p.now.Add(time.Hour)
	p.poll(t)
	if got := p.state(t, job.ID); got != jobs.Working {
		t.Fatalf("the reply was lost: %q", got)
	}
}

func TestAHugeReplyBacklogIsReadInShorterSpans(t *testing.T) {
	p := newFakePolling(t)
	job := p.startedBy(t, p.tracker.assign)
	if _, _, err := p.store.Apply(t.Context(), job.ID, noChange("Which page?")); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	// More replies came than one read returns, so a poll asks for shorter spans until one fits.
	p.tracker.maxReplies = 1
	p.now = p.now.Add(time.Minute)
	p.tracker.reply("a1", "octo", "The checkout page.", p.now.Add(-30*time.Second))
	p.tracker.reply("a1", "octo", "And the cart.", p.now.Add(-10*time.Second))
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.poll(t)
	if got := p.state(t, job.ID); got != jobs.Working {
		t.Fatalf("the reply in the backlog was never read: %q", got)
	}
	if log := p.jobLog(t, job.ID); !strings.Contains(log, "The checkout page.") || strings.Contains(log, "And the cart.") {
		t.Fatalf("log:\n%s", log)
	}
}

// refusingReplies is an orchestrator that refuses a reply with err while err is set.
type refusingReplies struct {
	orchestrator.Orchestrator
	err error
}

func (r *refusingReplies) Signal(ctx context.Context, jobID string, signal orchestrator.Signal) (jobstore.Job, error) {
	if _, reply := signal.(orchestrator.Reply); reply && r.err != nil {
		return jobstore.Job{}, r.err
	}
	return r.Orchestrator.Signal(ctx, jobID, signal)
}

// A reply to a job whose issue another job holds waits for a later poll, as one to a job that is
// still running does.
func TestRepliesWaitWhileAnotherJobHoldsTheIssue(t *testing.T) {
	for name, refusal := range map[string]error{
		"still working": jobs.ErrStillWorking,
		"issue taken":   &jobs.IssueTakenError{JobID: "j_other", Repo: "owner/repo", IssueNumber: 7},
	} {
		t.Run(name, func(t *testing.T) {
			p := newFakePolling(t)
			job := p.startedBy(t, p.tracker.assign)
			if _, _, err := p.store.Apply(t.Context(), job.ID, noChange("Which page?")); err != nil {
				t.Fatal(err)
			}
			p.poll(t)
			refuse := &refusingReplies{Orchestrator: p.poller.Intake.Orchestrator, err: refusal}
			p.poller.Intake.Orchestrator = refuse
			p.now = p.now.Add(time.Minute)
			p.tracker.reply("a1", "octo", "The checkout page.", p.now)
			p.poll(t)
			if got := p.state(t, job.ID); got != jobs.Done {
				t.Fatalf("a refused reply ran the job: %q", got)
			}
			refuse.err = nil
			p.now = p.now.Add(time.Minute)
			p.poll(t)
			if got := p.state(t, job.ID); got != jobs.Working {
				t.Fatalf("the reply was lost: %q", got)
			}
		})
	}
}

func TestMovingOrUnassigningAnIssueCancelsItsJob(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(map[string]tracker.IssueState)
		cancel bool
	}{
		{"unassigned", func(states map[string]tracker.IssueState) { states["a1"] = tracker.IssueState{Active: true} }, true},
		{"moved out of In Progress", func(states map[string]tracker.IssueState) { states["a1"] = tracker.IssueState{Assigned: true} }, true},
		{"gone", func(states map[string]tracker.IssueState) { delete(states, "a1") }, true},
		{"still in progress", func(map[string]tracker.IssueState) {}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := newFakePolling(t)
			job := p.startedBy(t, p.tracker.assign)
			p.poll(t)
			if got := p.state(t, job.ID); got != jobs.Working {
				t.Fatalf("state before the change = %q", got)
			}
			test.change(p.tracker.states)
			p.poll(t)
			want := jobs.Working
			if test.cancel {
				want = jobs.Cancelled
			}
			if got := p.state(t, job.ID); got != want {
				t.Fatalf("state = %q, want %q", got, want)
			}
		})
	}
}

func TestAJobIsNotCancelledBeforeItsIssueReachedInProgress(t *testing.T) {
	p := newFakePolling(t)
	p.tracker.failStarts = 1
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.tracker.assign("a1", "ENG", "octo", p.now)
	// The start fails when it is delivered, and is tried again later.
	p.poll(t)
	job := p.jobs(t)[0]
	if told := p.tracker.told["a1"]; len(told) != 0 {
		t.Fatalf("told = %q, want the failed start to leave the issue", told)
	}
	// The issue is not in progress, because the start failed. That is not a person moving
	// it, so the job keeps going.
	p.poll(t)
	if got := p.state(t, job.ID); got != jobs.Working {
		t.Fatalf("state = %q", got)
	}
	p.now = p.now.Add(time.Hour)
	p.poll(t)
	if told := p.tracker.told["a1"]; !slices.Equal(told, []string{"start"}) {
		t.Fatalf("told = %q", told)
	}
	p.poll(t)
	if got := p.state(t, job.ID); got != jobs.Working {
		t.Fatalf("state = %q", got)
	}
}
