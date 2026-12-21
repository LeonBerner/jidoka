package sources

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

const maxBackoff = 5 * time.Minute

var ErrRateLimited = errors.New("rate limited")

type TrackerRules struct {
	DefaultPipeline string
	Repositories    []string
	// Projects maps a project name or ID to a repository. A project's mapping
	// wins over its team's.
	Projects map[string]string
	Teams    map[string]string
}

func (rules TrackerRules) Route(assignment tracker.Assignment) (string, string) {
	if assignment.Repo != "" {
		for _, repository := range rules.Repositories {
			if strings.EqualFold(repository, assignment.Repo) {
				return repository, ""
			}
		}
		return "", fmt.Sprintf("repository %q is not connected", assignment.Repo)
	}
	if repository, ok := rules.Projects[assignment.ProjectID]; ok && assignment.ProjectID != "" {
		return repository, ""
	}
	for project, repository := range rules.Projects {
		if assignment.Project != "" && strings.EqualFold(project, assignment.Project) {
			return repository, ""
		}
	}
	for team, repository := range rules.Teams {
		if assignment.Team != "" && strings.EqualFold(team, assignment.Team) {
			return repository, ""
		}
	}
	if assignment.Project == "" {
		return "", fmt.Sprintf("team %q is not connected", assignment.Team)
	}
	return "", fmt.Sprintf("project %q and team %q are not connected", assignment.Project, assignment.Team)
}

func (rules TrackerRules) Pipeline(assignment tracker.Assignment, may func(tracker.User) (bool, error)) (pipeline string, fromLabel bool, reason string, err error) {
	pipeline, fromLabel, reason, err = labelValue(assignment, "pipeline:", "pipeline", may)
	if !fromLabel {
		return rules.DefaultPipeline, false, "", nil
	}
	return pipeline, true, reason, err
}

// BaseBranch reads a base:<branch> label. An empty branch with no reason is the
// default branch of the repository.
func (TrackerRules) BaseBranch(assignment tracker.Assignment, may func(tracker.User) (bool, error)) (branch, reason string, err error) {
	branch, _, reason, err = labelValue(assignment, "base:", "base branch", may)
	return branch, reason, err
}

// labelValue reads the one value that the labels with prefix name. A label counts only when
// someone who may start jobs put it on. found is true when any label has the prefix.
func labelValue(assignment tracker.Assignment, prefix, what string, may func(tracker.User) (bool, error)) (value string, found bool, reason string, err error) {
	var named []string
	for _, label := range assignment.Labels {
		trimmed := strings.TrimSpace(label.Name)
		name, ok := cutLabel(trimmed, prefix)
		if !ok {
			continue
		}
		if name == "" {
			return "", true, fmt.Sprintf("label %q does not name a %s", trimmed, what), nil
		}
		allowed, err := may(label.By)
		if err != nil {
			return "", true, "", err
		}
		if !allowed {
			return "", true, fmt.Sprintf("label %q was not put on by someone who may start jobs", trimmed), nil
		}
		if quoted := fmt.Sprintf("%q", name); !slices.Contains(named, quoted) {
			named = append(named, quoted)
			value = name
		}
	}
	switch len(named) {
	case 0:
		return "", false, "", nil
	case 1:
		return value, true, "", nil
	}
	slices.Sort(named)
	return "", true, fmt.Sprintf("multiple conflicting %s labels (%s)", what, strings.Join(named, ", ")), nil
}

func cutLabel(label, prefix string) (string, bool) {
	if len(label) >= len(prefix) && strings.EqualFold(label[:len(prefix)], prefix) {
		return strings.TrimSpace(label[len(prefix):]), true
	}
	return "", false
}

func trackerPrompt(assignment tracker.Assignment) string {
	prompt := strings.TrimSpace(assignment.Title)
	if body := strings.TrimSpace(assignment.Body); body != "" {
		prompt += "\n\n" + body
	}
	if assignment.Identifier != "" || assignment.URL != "" {
		prompt += fmt.Sprintf("\n\nIssue %s: %s", assignment.Identifier, assignment.URL)
	}
	return prompt
}

type Poller struct {
	Tracker        tracker.Tracker
	Rules          TrackerRules
	Senders        Senders
	Intake         *Intake
	Store          *jobstore.Store
	Interval       time.Duration
	MaxJobsPerHour int
	Log            io.Writer
	now            func() time.Time
	sleep          func(context.Context, time.Duration) bool

	mu      sync.Mutex
	started []time.Time
}

func (p *Poller) Run(ctx context.Context) {
	wait := p.Interval
	for {
		err := p.Poll(ctx)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			wait = min(max(wait*2, p.Interval), maxBackoff)
			fmt.Fprintf(p.log(), "jidoka: %s: %v; next poll in %s\n", p.Tracker.Name(), err, wait)
		default:
			wait = p.Interval
		}
		if !p.wait(ctx, wait) {
			return
		}
	}
}

func (p *Poller) wait(ctx context.Context, d time.Duration) bool {
	if p.sleep != nil {
		return p.sleep(ctx, d)
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (p *Poller) log() io.Writer {
	if p.Log == nil {
		return io.Discard
	}
	return p.Log
}

func (p *Poller) clock() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

// The cursor moves past a timestamp only when the poller handled every assignment at that
// timestamp. So a mid-batch cap, error or restart neither misses nor repeats one.
func (p *Poller) Poll(ctx context.Context) error {
	name, scope := p.Tracker.Name(), p.Tracker.Scope()
	since, found, err := p.Store.Cursor(ctx, name, scope)
	if err != nil {
		return err
	}
	if !found {
		// The first poll starts from now, so turning the tracker on does not
		// start a job for every issue it was ever given.
		since = p.clock()
		if err := p.Store.SetCursor(ctx, name, scope, since); err != nil {
			return err
		}
	}
	assignments, err := p.Tracker.Assignments(ctx, since)
	if err != nil {
		return err
	}
	started := 0
	advanced := since
	for i, assignment := range assignments {
		outcome, err := p.handle(ctx, assignment)
		if err != nil {
			return err
		}
		if outcome == handledLater {
			break
		}
		if outcome == handledStarted {
			started++
		}
		advanced = maxTime(advanced, assignment.UpdatedAt)
		if i+1 < len(assignments) && !assignments[i+1].UpdatedAt.After(advanced) {
			continue
		}
		if advanced.After(since) {
			since = advanced
			if err := p.Store.SetCursor(ctx, name, scope, since); err != nil {
				return err
			}
		}
	}
	fmt.Fprintf(p.log(), "jidoka: %s: %d assignments, %d jobs started\n", name, len(assignments), started)
	// A tracker that will not answer about replies must not stop the check that
	// cancels the jobs whose issues moved.
	return errors.Join(p.replies(ctx), p.watch(ctx))
}

const repliesCursor = "#replies"

func (p *Poller) replies(ctx context.Context) error {
	name := p.Tracker.Name()
	since, found, err := p.Store.Cursor(ctx, name, p.repliesKey())
	if err != nil {
		return err
	}
	if !found {
		return p.Store.SetCursor(ctx, name, p.repliesKey(), p.clock())
	}
	// Asking for a shorter span keeps the cursor moving forward.
	var until time.Time
	replies, err := p.Tracker.Replies(ctx, since, until)
	for span := p.clock().Sub(since); errors.Is(err, tracker.ErrTooManyReplies) && span > time.Second; {
		span /= 2
		until = since.Add(span)
		replies, err = p.Tracker.Replies(ctx, since, until)
	}
	if err != nil {
		return err
	}
	// The cursor moves to just before the first reply left waiting, so it is
	// read again. Replies read twice are skipped by their comment key.
	cursor := maxTime(since, until)
	var order []string
	batches := map[string][]jobs.Comment{}
	first := map[string]time.Time{}
	// A run for several replies acts for who wrote the newest.
	actsFor := map[string]jobs.ActsFor{}
	for _, reply := range replies {
		record, err := p.Store.JobBySourceKey(ctx, reply.Key)
		if errors.Is(err, jobstore.ErrNotFound) {
			cursor = maxTime(cursor, reply.CreatedAt)
			continue
		}
		if err != nil {
			return err
		}
		key := name + "-comment:" + reply.ID
		if _, err := p.Store.JobBySourceKey(ctx, key); err == nil {
			cursor = maxTime(cursor, reply.CreatedAt)
			continue
		} else if !errors.Is(err, jobstore.ErrNotFound) {
			return err
		}
		if !reply.CreatedAt.After(record.CreatedAt) {
			cursor = maxTime(cursor, reply.CreatedAt)
			continue
		}
		sender, refused, err := p.maySend(ctx, reply.Author, access.Request{Repo: record.Repo, Action: "take a reply to a job", Target: record.ID})
		switch {
		case err != nil:
			fmt.Fprintf(p.log(), "jidoka: %s reply on job %s waits: %v\n", name, record.ID, err)
			cursor = minTime(cursor, reply.CreatedAt.Add(-time.Nanosecond))
			return p.runReplies(ctx, order, batches, first, actsFor, cursor)
		case refused != "":
			fmt.Fprintf(p.log(), "jidoka: %s reply on job %s ignored: %s\n", name, record.ID, refused)
		case record.State == jobs.Working || record.State == jobs.Waiting:
			cursor = minTime(cursor, reply.CreatedAt.Add(-time.Nanosecond))
			return p.runReplies(ctx, order, batches, first, actsFor, cursor)
		default:
			if _, seen := batches[record.ID]; !seen {
				order = append(order, record.ID)
				first[record.ID] = reply.CreatedAt
			}
			actsFor[record.ID] = sender
			batches[record.ID] = append(batches[record.ID], jobs.Comment{Body: strings.TrimSpace(reply.Body), Key: key})
		}
		cursor = maxTime(cursor, reply.CreatedAt)
	}
	return p.runReplies(ctx, order, batches, first, actsFor, cursor)
}

func (p *Poller) runReplies(ctx context.Context, order []string, batches map[string][]jobs.Comment, first map[string]time.Time, actsFor map[string]jobs.ActsFor, cursor time.Time) error {
	name := p.Tracker.Name()
	for _, jobID := range order {
		wait := func(reason string) {
			cursor = minTime(cursor, first[jobID].Add(-time.Nanosecond))
			fmt.Fprintf(p.log(), "jidoka: %s replies on job %s wait: %s\n", name, jobID, reason)
		}
		if !p.allow(p.clock()) {
			wait(fmt.Sprintf("%d jobs started in the last hour", p.MaxJobsPerHour))
			continue
		}
		_, err := p.Intake.Orchestrator.Signal(ctx, jobID, orchestrator.Reply{By: name, ActsFor: actsFor[jobID], Comments: batches[jobID]})
		switch {
		case errors.Is(err, jobs.ErrStillWorking):
			p.unallow()
			wait("the job is running")
		case errors.Is(err, jobs.ErrIssueTaken):
			p.unallow()
			wait(err.Error())
		case access.Permanent(err):
			p.unallow()
			fmt.Fprintf(p.log(), "jidoka: %s replies on job %s ignored: %v\n", name, jobID, err)
		case err != nil:
			return err
		default:
			fmt.Fprintf(p.log(), "jidoka: %s replies ran job %s again\n", name, jobID)
		}
	}
	return p.Store.SetCursor(ctx, name, p.repliesKey(), cursor)
}

func (p *Poller) repliesKey() string { return p.Tracker.Scope() + repliesCursor }

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

type handled int

const (
	handledLater handled = iota
	handledStarted
	handledSkipped
)

func (p *Poller) handle(ctx context.Context, assignment tracker.Assignment) (handled, error) {
	name := p.Tracker.Name()
	if _, err := p.Store.JobBySourceKey(ctx, assignment.Key); err == nil {
		return handledSkipped, nil
	} else if !errors.Is(err, jobstore.ErrNotFound) {
		return handledLater, err
	}
	ignore := func(reason string) {
		fmt.Fprintf(p.log(), "jidoka: %s issue %s ignored: %s\n", name, assignment.Identifier, reason)
	}
	repository, routeReason := p.Rules.Route(assignment)
	request := access.Request{Repo: repository, Action: "start a job", Target: assignment.Key}
	if routeReason != "" {
		request.Repo = assignment.Repo
	}
	actsFor, refused, err := p.maySend(ctx, assignment.Actor, request)
	if err != nil {
		return handledLater, err
	}
	if refused != "" {
		ignore(refused)
		return handledSkipped, nil
	}
	if routeReason != "" {
		// Only someone who may send work hears that an issue maps to no
		// repository. So anyone else who can hand Jidoka an issue learns nothing
		// of its config.
		ignore(routeReason)
		return handledSkipped, p.unrouted(ctx, assignment, routeReason)
	}
	unread, err := p.textUnread(ctx, assignment, repository)
	if err != nil {
		return handledLater, err
	}
	if unread != "" {
		ignore("its text may have changed since it was handed over")
		return handledSkipped, p.tellOnce(ctx, assignment, unreadCursor, "Jidoka did not start a job for this issue: "+unread+".")
	}
	may := func(by tracker.User) (bool, error) {
		_, refused, err := p.maySend(ctx, by, request)
		return refused == "", err
	}
	pipeline, fromLabel, pipelineReason, err := p.Rules.Pipeline(assignment, may)
	if err != nil {
		return handledLater, err
	}
	if pipelineReason != "" {
		ignore(pipelineReason)
		return handledSkipped, p.invalidPipeline(ctx, assignment, pipelineReason, fromLabel)
	}
	resolvedPipeline, resolvedVars, validationReason := p.validatePipeline(pipeline)
	if validationReason != "" {
		ignore(validationReason)
		return handledSkipped, p.invalidPipeline(ctx, assignment, validationReason, fromLabel)
	}
	baseBranch, baseReason, err := p.baseBranch(ctx, assignment, repository, may)
	if err != nil {
		return handledLater, err
	}
	if baseReason != "" {
		ignore(baseReason)
		return handledSkipped, p.tellOnce(ctx, assignment, invalidBaseBranchCursor, "Jidoka cannot start a job for this issue: "+baseReason+".\n\n"+
			"Update or remove the `base:<branch>` label so it names one branch of "+repository+", and Jidoka will pick the issue up again.")
	}
	if !p.allow(p.clock()) {
		fmt.Fprintf(p.log(), "jidoka: %s issue %s waits: %d jobs started in the last hour\n", name, assignment.Identifier, p.MaxJobsPerHour)
		return handledLater, nil
	}
	job := start{
		source:       name,
		origin:       name,
		by:           name,
		actsFor:      actsFor,
		key:          assignment.Key,
		link:         assignment.URL,
		pipeline:     resolvedPipeline,
		repo:         repository,
		baseBranch:   baseBranch,
		prompt:       trackerPrompt(assignment),
		preResolved:  true,
		resolvedVars: resolvedVars,
	}
	record, created, err := p.Intake.start(ctx, job)
	if refusedByStart(err) {
		p.unallow()
		ignore(err.Error())
		return handledSkipped, nil
	}
	if err != nil {
		p.unallow()
		return handledLater, err
	}
	if !created {
		p.unallow()
		return handledSkipped, nil
	}
	fmt.Fprintf(p.log(), "jidoka: %s issue %s started job %s\n", name, assignment.Identifier, record.ID)
	return handledStarted, nil
}

func (p *Poller) validatePipeline(selected string) (string, map[string]string, string) {
	var defaultPipeline string
	var pipelines func(string) (factory.Pipeline, bool)
	if p.Intake != nil {
		defaultPipeline, pipelines = p.Intake.pipelineConfig()
	}
	if selected == "" {
		selected = defaultPipeline
	}
	if pipelines == nil {
		return "", nil, fmt.Sprintf("pipeline %q does not exist", selected)
	}
	pipeline, ok := pipelines(selected)
	if !ok {
		return "", nil, fmt.Sprintf("pipeline %q does not exist", selected)
	}
	if required := pipeline.RequiredInputs(); len(required) > 0 {
		return "", nil, fmt.Sprintf("pipeline %q declares required inputs (%s) with no default", selected, strings.Join(required, ", "))
	}
	resolvedVars, err := pipeline.ResolveVars(nil)
	if err != nil {
		return "", nil, fmt.Sprintf("pipeline %q cannot run without inputs: %v", selected, err)
	}
	return selected, resolvedVars, ""
}

const invalidPipelineCursor = "#invalid-pipeline:"

func (p *Poller) invalidPipeline(ctx context.Context, assignment tracker.Assignment, reason string, fromLabel bool) error {
	comment := "Jidoka cannot start a job for this issue: " + reason + ".\n\n" +
		"Update the pipeline configuration in Jidoka, then hand the issue to Jidoka again."
	if fromLabel {
		comment = "Jidoka cannot start a job for this issue: " + reason + ".\n\n" +
			"Update or remove the `pipeline:<name>` label so it names a valid pipeline with no required inputs, and Jidoka will pick the issue up again."
	}
	return p.tellOnce(ctx, assignment, invalidPipelineCursor, comment)
}

const invalidBaseBranchCursor = "#invalid-base-branch:"

// baseBranch reads the base branch that the labels of the issue name. An error is no answer, so the
// poll tries again.
func (p *Poller) baseBranch(ctx context.Context, assignment tracker.Assignment, repository string, may func(tracker.User) (bool, error)) (branch, reason string, err error) {
	branch, reason, err = p.Rules.BaseBranch(assignment, may)
	if branch == "" || reason != "" || err != nil {
		return branch, reason, err
	}
	if err := runnerv1.ValidateBaseBranch(branch); err != nil {
		return "", fmt.Sprintf("label %q does not name a valid branch: %v", "base:"+branch, err), nil
	}
	host, repo, err := p.Intake.forges().Resolve(repository)
	if err != nil {
		return "", "", err
	}
	exists, err := host.BranchExists(ctx, repo, branch)
	if err != nil {
		return "", "", fmt.Errorf("look up branch %q of %s: %w", branch, repository, err)
	}
	if !exists {
		return "", fmt.Sprintf("%s has no branch %q", repository, branch), nil
	}
	return branch, "", nil
}

const unroutedCursor = "#unrouted:"

func (p *Poller) unrouted(ctx context.Context, assignment tracker.Assignment, reason string) error {
	return p.tellOnce(ctx, assignment, unroutedCursor, p.Tracker.Unrouted(reason))
}

// The comment is only an explanation, so tellOnce logs a tracker that refuses it and does not stop
// the poll.
func (p *Poller) tellOnce(ctx context.Context, assignment tracker.Assignment, cursor, comment string) error {
	name := p.Tracker.Name()
	told, found, err := p.Store.Cursor(ctx, name, cursor+assignment.Issue)
	if err != nil {
		return err
	}
	if found && !assignment.GivenAt.After(told) {
		return nil
	}
	if err := p.Tracker.Comment(ctx, assignment.Issue, comment, ""); err != nil {
		fmt.Fprintf(p.log(), "jidoka: %s issue %s: comment failed: %v\n", name, assignment.Identifier, err)
		return nil
	}
	return p.Store.SetCursor(ctx, name, cursor+assignment.Issue, assignment.GivenAt)
}

func (p *Poller) allow(now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	kept := p.started[:0]
	for _, at := range p.started {
		if now.Sub(at) < time.Hour {
			kept = append(kept, at)
		}
	}
	p.started = kept
	if p.MaxJobsPerHour > 0 && len(p.started) >= p.MaxJobsPerHour {
		return false
	}
	p.started = append(p.started, now)
	return true
}

func (p *Poller) unallow() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.started) > 0 {
		p.started = p.started[:len(p.started)-1]
	}
}

// What the tracker is told about a job is not sent from here. The jobs store writes it to the
// outbox with the event that causes it, and the engine delivers it.
func (p *Poller) watch(ctx context.Context) error {
	name := p.Tracker.Name()
	found, err := p.Store.TrackerJobs(ctx, name)
	if err != nil {
		return err
	}
	watched := map[string]jobstore.TrackerJob{}
	for _, job := range found {
		issue, ok := strings.CutPrefix(job.SourceKey, name+":")
		if !ok || !p.owns(issue) {
			continue
		}
		// The poller watches only a job whose issue Jidoka moved to In Progress on
		// an earlier poll. So it never reads a slow write as a move.
		if job.Started {
			watched[issue] = job
		}
	}
	return p.cancelMoved(ctx, watched)
}

// Another tracker with the same name may own the issue.
func (p *Poller) owns(issue string) bool {
	scope := p.Tracker.Scope()
	return scope == "" || strings.HasPrefix(issue, scope+"/")
}

func (p *Poller) cancelMoved(ctx context.Context, watched map[string]jobstore.TrackerJob) error {
	if len(watched) == 0 {
		return nil
	}
	issues := make([]string, 0, len(watched))
	for issue := range watched {
		issues = append(issues, issue)
	}
	slices.Sort(issues)
	states, err := p.Tracker.States(ctx, issues)
	if err != nil {
		return err
	}
	name := p.Tracker.Name()
	for _, issue := range issues {
		state, found := states[issue]
		if found && state.Assigned && state.Active {
			continue
		}
		job := watched[issue]
		if _, err := p.Intake.Orchestrator.Cancel(ctx, job.JobID, name); err != nil && !errors.Is(err, jobs.ErrEnded) {
			return err
		}
		fmt.Fprintf(p.log(), "jidoka: %s issue %s left In Progress or Jidoka; cancelled job %s\n", name, issue, job.JobID)
	}
	return nil
}
