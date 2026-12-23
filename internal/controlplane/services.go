package controlplane

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/metrics"
	"github.com/LeonBerner/jidoka/internal/sources"
	"github.com/LeonBerner/jidoka/internal/traces"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

var callBuckets = []float64{0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

const (
	outcomeOK          = "ok"
	outcomeCanceled    = "canceled"
	outcomeNotFound    = "not_found"
	outcomeRateLimited = "rate_limited"
	outcomeTransient   = "transient"
	outcomePermanent   = "permanent"
	outcomeConflict    = "conflict"
	outcomeError       = "error"
)

type calls struct {
	forge, tracker, collector metrics.Histogram
}

func newCalls(meter metrics.Meter) calls {
	return calls{
		forge: meter.Histogram("jidoka_forge_call_seconds",
			"Seconds a call to a forge took, by the forge's kind, the operation and how it ended.", callBuckets, "service", "operation", "outcome"),
		tracker: meter.Histogram("jidoka_tracker_call_seconds",
			"Seconds a call to an issue tracker took, by the tracker, the operation and how it ended.", callBuckets, "service", "operation", "outcome"),
		collector: meter.Histogram("jidoka_collector_call_seconds",
			"Seconds a call to a trace collector took, by its protocol, the operation and how it ended.", callBuckets, "service", "operation", "outcome"),
	}
}

func outcome(ctx context.Context, err error) string {
	switch {
	case err == nil:
		return outcomeOK
	case ctx.Err() != nil, errors.Is(err, context.Canceled):
		return outcomeCanceled
	case errors.Is(err, traces.ErrPermanent):
		return outcomePermanent
	}
	switch forge.KindOf(err) {
	case forge.NotFound:
		return outcomeNotFound
	case forge.RateLimited:
		return outcomeRateLimited
	case forge.Transient:
		return outcomeTransient
	case forge.Permanent:
		return outcomePermanent
	case forge.Conflict:
		return outcomeConflict
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return outcomeTransient
	}
	return outcomeError
}

func timed[T any](ctx context.Context, h metrics.Histogram, service, operation string, call func() (T, error)) (T, error) {
	start := time.Now()
	value, err := call()
	h.Observe(time.Since(start).Seconds(), service, operation, outcome(ctx, err))
	return value, err
}

func timedErr(ctx context.Context, h metrics.Histogram, service, operation string, call func() error) error {
	_, err := timed(ctx, h, service, operation, func() (struct{}, error) { return struct{}{}, call() })
	return err
}

// A forge is named by its kind and never by its host.
func (c calls) measureForges(forges forge.Forges) forge.Forges {
	measured := make(forge.Forges, len(forges))
	for host, f := range forges {
		if f == nil {
			measured[host] = nil
			continue
		}
		measured[host] = measuredForge{next: f, calls: c.forge, service: f.Endpoint().Kind}
	}
	return measured
}

func (c calls) measureTracker(t tracker.Tracker) tracker.Tracker {
	return measuredTracker{next: t, calls: c.tracker, service: t.Name()}
}

func (c calls) measurePollers(pollers []*sources.Poller) {
	for _, poller := range pollers {
		if poller != nil && poller.Tracker != nil {
			poller.Tracker = c.measureTracker(poller.Tracker)
		}
	}
}

func (c calls) measureExporter(exporter engine.SpanExporter) engine.SpanExporter {
	if exporter == nil {
		return nil
	}
	return measuredExporter{next: exporter, calls: c.collector}
}

// measuredForge embeds nothing, so a method added to forge.Forge fails to
// compile here until it is measured too.
type measuredForge struct {
	next    forge.Forge
	calls   metrics.Histogram
	service string
}

var _ forge.Forge = measuredForge{}

func (m measuredForge) FindPR(ctx context.Context, repo forge.RepoRef, branch, base string) (*forge.PR, error) {
	return timed(ctx, m.calls, m.service, "find_pr", func() (*forge.PR, error) { return m.next.FindPR(ctx, repo, branch, base) })
}

func (m measuredForge) PRByNumber(ctx context.Context, repo forge.RepoRef, number int) (*forge.PR, error) {
	return timed(ctx, m.calls, m.service, "pr_by_number", func() (*forge.PR, error) { return m.next.PRByNumber(ctx, repo, number) })
}

func (m measuredForge) PullRequest(ctx context.Context, repo forge.RepoRef, number int) (forge.PullRequest, error) {
	return timed(ctx, m.calls, m.service, "pull_request", func() (forge.PullRequest, error) { return m.next.PullRequest(ctx, repo, number) })
}

func (m measuredForge) Checks(ctx context.Context, repo forge.RepoRef, number int) ([]forge.Check, error) {
	return timed(ctx, m.calls, m.service, "checks", func() ([]forge.Check, error) { return m.next.Checks(ctx, repo, number) })
}

func (m measuredForge) CheckOutput(ctx context.Context, repo forge.RepoRef, number int, check forge.Check) (forge.CheckOutput, error) {
	return timed(ctx, m.calls, m.service, "check_output", func() (forge.CheckOutput, error) { return m.next.CheckOutput(ctx, repo, number, check) })
}

func (m measuredForge) RerunCheck(ctx context.Context, repo forge.RepoRef, number int, check forge.Check) error {
	return timedErr(ctx, m.calls, m.service, "rerun_check", func() error { return m.next.RerunCheck(ctx, repo, number, check) })
}

func (m measuredForge) RequiredChecks(ctx context.Context, repo forge.RepoRef, number int) ([]forge.RequiredCheck, error) {
	return timed(ctx, m.calls, m.service, "required_checks", func() ([]forge.RequiredCheck, error) { return m.next.RequiredChecks(ctx, repo, number) })
}

func (m measuredForge) UnmetRules(ctx context.Context, repo forge.RepoRef, number int, starter forge.Account) ([]string, error) {
	return timed(ctx, m.calls, m.service, "unmet_rules", func() ([]string, error) { return m.next.UnmetRules(ctx, repo, number, starter) })
}

func (m measuredForge) Merge(ctx context.Context, repo forge.RepoRef, number int, head string) (forge.MergeResult, error) {
	return timed(ctx, m.calls, m.service, "merge", func() (forge.MergeResult, error) { return m.next.Merge(ctx, repo, number, head) })
}

func (m measuredForge) DeleteBranch(ctx context.Context, repo forge.RepoRef, number int) error {
	return timedErr(ctx, m.calls, m.service, "delete_branch", func() error { return m.next.DeleteBranch(ctx, repo, number) })
}

func (m measuredForge) Close(ctx context.Context, repo forge.RepoRef, number int) error {
	return timedErr(ctx, m.calls, m.service, "close", func() error { return m.next.Close(ctx, repo, number) })
}

func (m measuredForge) UpdateBranch(ctx context.Context, repo forge.RepoRef, number int) error {
	return timedErr(ctx, m.calls, m.service, "update_branch", func() error { return m.next.UpdateBranch(ctx, repo, number) })
}

func (m measuredForge) Parents(ctx context.Context, repo forge.RepoRef, sha string) ([]string, error) {
	return timed(ctx, m.calls, m.service, "parents", func() ([]string, error) { return m.next.Parents(ctx, repo, sha) })
}

func (m measuredForge) MergedPRs(ctx context.Context, repo forge.RepoRef, commits []string) (map[string][]int, error) {
	return timed(ctx, m.calls, m.service, "merged_prs", func() (map[string][]int, error) { return m.next.MergedPRs(ctx, repo, commits) })
}

func (m measuredForge) OnBase(ctx context.Context, repo forge.RepoRef, number int, sha string) (bool, error) {
	return timed(ctx, m.calls, m.service, "on_base", func() (bool, error) { return m.next.OnBase(ctx, repo, number, sha) })
}

func (m measuredForge) PullDiff(ctx context.Context, repo forge.RepoRef, number int) (string, error) {
	return timed(ctx, m.calls, m.service, "pull_diff", func() (string, error) { return m.next.PullDiff(ctx, repo, number) })
}

func (m measuredForge) Reviews(ctx context.Context, repo forge.RepoRef, number int) ([]forge.Review, error) {
	return timed(ctx, m.calls, m.service, "reviews", func() ([]forge.Review, error) { return m.next.Reviews(ctx, repo, number) })
}

func (m measuredForge) ReviewComments(ctx context.Context, repo forge.RepoRef, number int) ([]forge.ReviewComment, error) {
	return timed(ctx, m.calls, m.service, "review_comments", func() ([]forge.ReviewComment, error) { return m.next.ReviewComments(ctx, repo, number) })
}

func (m measuredForge) PullCommits(ctx context.Context, repo forge.RepoRef, number int) ([]forge.Commit, error) {
	return timed(ctx, m.calls, m.service, "pull_commits", func() ([]forge.Commit, error) { return m.next.PullCommits(ctx, repo, number) })
}

func (m measuredForge) Comment(ctx context.Context, repo forge.RepoRef, number int, body string) error {
	return timedErr(ctx, m.calls, m.service, "comment", func() error { return m.next.Comment(ctx, repo, number, body) })
}

func (m measuredForge) AddLabel(ctx context.Context, repo forge.RepoRef, number int, label string) error {
	return timedErr(ctx, m.calls, m.service, "add_label", func() error { return m.next.AddLabel(ctx, repo, number, label) })
}

func (m measuredForge) RemoveLabel(ctx context.Context, repo forge.RepoRef, number int, label string) error {
	return timedErr(ctx, m.calls, m.service, "remove_label", func() error { return m.next.RemoveLabel(ctx, repo, number, label) })
}

func (m measuredForge) Issue(ctx context.Context, repo forge.RepoRef, number int) (forge.Issue, error) {
	return timed(ctx, m.calls, m.service, "issue", func() (forge.Issue, error) { return m.next.Issue(ctx, repo, number) })
}

func (m measuredForge) Access(ctx context.Context, repo forge.RepoRef) (forge.Access, error) {
	return timed(ctx, m.calls, m.service, "access", func() (forge.Access, error) { return m.next.Access(ctx, repo) })
}

func (m measuredForge) Permission(ctx context.Context, repo forge.RepoRef, account forge.Account) (forge.Permission, error) {
	return timed(ctx, m.calls, m.service, "permission", func() (forge.Permission, error) { return m.next.Permission(ctx, repo, account) })
}

func (m measuredForge) Reads(ctx context.Context, repo forge.RepoRef, account forge.Account) (bool, error) {
	return timed(ctx, m.calls, m.service, "reads", func() (bool, error) { return m.next.Reads(ctx, repo, account) })
}

func (m measuredForge) ReadsAll(ctx context.Context, repo forge.RepoRef, account forge.Account) (bool, error) {
	return timed(ctx, m.calls, m.service, "reads_all", func() (bool, error) { return m.next.ReadsAll(ctx, repo, account) })
}

func (m measuredForge) ReadThrough(ctx context.Context, repo forge.RepoRef, read forge.Read) (*http.Response, error) {
	return timed(ctx, m.calls, m.service, "read_through", func() (*http.Response, error) { return m.next.ReadThrough(ctx, repo, read) })
}

func (m measuredForge) BranchExists(ctx context.Context, repo forge.RepoRef, name string) (bool, error) {
	return timed(ctx, m.calls, m.service, "branch_exists", func() (bool, error) { return m.next.BranchExists(ctx, repo, name) })
}

func (m measuredForge) Blobs(ctx context.Context, repo forge.RepoRef, ref string, paths []string) (string, map[string]string, error) {
	var blobs map[string]string
	commit, err := timed(ctx, m.calls, m.service, "blobs", func() (string, error) {
		commit, read, err := m.next.Blobs(ctx, repo, ref, paths)
		blobs = read
		return commit, err
	})
	return commit, blobs, err
}

func (m measuredForge) File(ctx context.Context, repo forge.RepoRef, commit, path string) ([]byte, error) {
	return timed(ctx, m.calls, m.service, "file", func() ([]byte, error) { return m.next.File(ctx, repo, commit, path) })
}

func (m measuredForge) StepToken(ctx context.Context, repo forge.RepoRef, scope forge.TokenScope) (string, error) {
	return timed(ctx, m.calls, m.service, "step_token", func() (string, error) { return m.next.StepToken(ctx, repo, scope) })
}

func (m measuredForge) ReadToken(ctx context.Context, repos []forge.RepoRef) (string, error) {
	return timed(ctx, m.calls, m.service, "read_token", func() (string, error) { return m.next.ReadToken(ctx, repos) })
}

func (m measuredForge) Identity(ctx context.Context) (forge.Identity, error) {
	return timed(ctx, m.calls, m.service, "identity", func() (forge.Identity, error) { return m.next.Identity(ctx) })
}

func (m measuredForge) Account(ctx context.Context, login string) (forge.Account, error) {
	return timed(ctx, m.calls, m.service, "account", func() (forge.Account, error) { return m.next.Account(ctx, login) })
}

func (m measuredForge) AccountByID(ctx context.Context, id string) (forge.Account, error) {
	return timed(ctx, m.calls, m.service, "account_by_id", func() (forge.Account, error) { return m.next.AccountByID(ctx, id) })
}

func (m measuredForge) Credit(ctx context.Context, repo forge.RepoRef, account forge.Account) (forge.Identity, error) {
	return timed(ctx, m.calls, m.service, "credit", func() (forge.Identity, error) { return m.next.Credit(ctx, repo, account) })
}

func (m measuredForge) Endpoint() forge.Endpoint { return m.next.Endpoint() }

func (m measuredForge) PRURL(repo forge.RepoRef, number int) string {
	return m.next.PRURL(repo, number)
}

func (m measuredForge) IssueURL(repo forge.RepoRef, number int) string {
	return m.next.IssueURL(repo, number)
}

// measuredTracker embeds nothing, as measuredForge does not.
type measuredTracker struct {
	next    tracker.Tracker
	calls   metrics.Histogram
	service string
}

var _ tracker.Tracker = measuredTracker{}

func (m measuredTracker) Name() string { return m.next.Name() }

func (m measuredTracker) Scope() string { return m.next.Scope() }

func (m measuredTracker) Unrouted(reason string) string { return m.next.Unrouted(reason) }

func (m measuredTracker) Assignments(ctx context.Context, since time.Time) ([]tracker.Assignment, error) {
	return timed(ctx, m.calls, m.service, "assignments", func() ([]tracker.Assignment, error) { return m.next.Assignments(ctx, since) })
}

func (m measuredTracker) Start(ctx context.Context, issue, key string) error {
	return timedErr(ctx, m.calls, m.service, "start", func() error { return m.next.Start(ctx, issue, key) })
}

func (m measuredTracker) Replies(ctx context.Context, since, until time.Time) ([]tracker.Reply, error) {
	return timed(ctx, m.calls, m.service, "replies", func() ([]tracker.Reply, error) { return m.next.Replies(ctx, since, until) })
}

func (m measuredTracker) Return(ctx context.Context, issue, comment, key string) error {
	return timedErr(ctx, m.calls, m.service, "return", func() error { return m.next.Return(ctx, issue, comment, key) })
}

func (m measuredTracker) Review(ctx context.Context, issue, comment, key string) error {
	return timedErr(ctx, m.calls, m.service, "review", func() error { return m.next.Review(ctx, issue, comment, key) })
}

func (m measuredTracker) Comment(ctx context.Context, issue, body, key string) error {
	return timedErr(ctx, m.calls, m.service, "comment", func() error { return m.next.Comment(ctx, issue, body, key) })
}

func (m measuredTracker) Fail(ctx context.Context, issue, reason, key string) error {
	return timedErr(ctx, m.calls, m.service, "fail", func() error { return m.next.Fail(ctx, issue, reason, key) })
}

func (m measuredTracker) Finish(ctx context.Context, issue, key string) error {
	return timedErr(ctx, m.calls, m.service, "finish", func() error { return m.next.Finish(ctx, issue, key) })
}

func (m measuredTracker) States(ctx context.Context, issues []string) (map[string]tracker.IssueState, error) {
	return timed(ctx, m.calls, m.service, "states", func() (map[string]tracker.IssueState, error) { return m.next.States(ctx, issues) })
}

type measuredExporter struct {
	next  engine.SpanExporter
	calls metrics.Histogram
}

func (m measuredExporter) Export(ctx context.Context, spans []traces.Span) error {
	return timedErr(ctx, m.calls, "otlp", "export", func() error { return m.next.Export(ctx, spans) })
}
