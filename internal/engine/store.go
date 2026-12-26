package engine

import (
	"context"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/runs"
)

// Store is what the engine needs from the place that keeps jobs. Each method that
// changes something is one step in one transaction. internal/jobs/store fills it,
// and a second program on this core uses that store too.
type Store interface {
	// The life of a job
	CreateJob(ctx context.Context, request record.NewJob) (record.Job, bool, error)
	Job(ctx context.Context, id string) (record.Job, error)
	JobsByID(ctx context.Context, ids []string) ([]record.Job, error)
	LiveJobs(ctx context.Context) ([]string, error)
	Request(ctx context.Context, job record.Job) string
	RequestKey(ctx context.Context, jobID string) (string, error)
	StartedBy(ctx context.Context, jobID string) (jobs.ActsFor, error)
	ApproveGate(ctx context.Context, jobID string, event jobs.GateApproved) (record.Job, error)
	DenyGate(ctx context.Context, jobID string, event jobs.GateDenied) (record.Job, error)
	SendBackGate(ctx context.Context, jobID string, event jobs.GateSentBack) (record.Job, error)
	ExpireGate(ctx context.Context, jobID string, now time.Time) (record.Job, bool, error)
	RunAgain(ctx context.Context, jobID, by string, actsFor jobs.ActsFor, again record.Again) (record.Job, error)
	Reply(ctx context.Context, jobID, by string, actsFor jobs.ActsFor, comments []jobs.Comment) (record.Job, error)
	Cancel(ctx context.Context, jobID, by string) (record.Job, error)
	CannotRun(ctx context.Context, jobID, reason string) error

	// Runs
	AwaitsRun(ctx context.Context, jobID string) (bool, error)
	QueueRun(ctx context.Context, jobID, harness string, snapshot record.Snapshot, queueTimeout time.Duration) (record.Run, error)
	QueuedRunOf(ctx context.Context, jobID string) (record.Run, bool, error)
	Queue(ctx context.Context, harnesses []string) ([]record.QueuedRun, error)
	WaitsForPlace(ctx context.Context, job record.Job, caps record.ProjectCaps) (*record.PlaceWait, error)
	TimeOutQueue(ctx context.Context, runID string, waited time.Duration, reason string, now time.Time) (record.Job, error)
	ClaimRuns(ctx context.Context, runner string, harnesses []string, leaseUntil time.Time, accept func(record.Run, record.Job) bool, caps record.ProjectCaps, most int) ([]record.Claim, error)
	RenewLease(ctx context.Context, runID string, leaseUntil time.Time) (stop bool, err error)
	ExpiredRuns(ctx context.Context) ([]record.Run, error)
	// When ExpireLease or CompleteRun returns false, the job did not move and the job that it returns is empty.
	ExpireLease(ctx context.Context, runID string, ending jobs.Ending) (record.Job, bool, error)
	CompleteRun(ctx context.Context, completion record.Completion, ending jobs.Ending, triggers, onMerge []record.Trigger) (record.Job, bool, error)
	Run(ctx context.Context, id string) (record.Run, error)
	RunningRuns(ctx context.Context) ([]record.RunningRun, error)
	RunStages(ctx context.Context, runID string) ([]runnerv1.StageResult, error)
	RunReviews(ctx context.Context, jobID string) ([][]runnerv1.Review, error)
	RunCheckpoint(ctx context.Context, runID string) (*runnerv1.Checkpoint, error)
	LatestCheckpoint(ctx context.Context, jobID string) (string, *runnerv1.Checkpoint, error)
	SetRunHome(ctx context.Context, runID string, home record.Home) error
	FirstHome(ctx context.Context, jobID string) (record.Home, error)
	SpendSince(ctx context.Context, since time.Time) (map[string]runs.Spend, error)

	// Pull requests
	shippingCheck
	SetShipping(ctx context.Context, listed record.Job, shipped record.Shipped) (record.Job, bool, error)
	SetPRState(ctx context.Context, listed record.Job, update record.PRUpdate) (record.Job, bool, error)
	ActOnPRComments(ctx context.Context, listed record.Job, batch jobs.CommentBatch) (record.Job, bool, error)
	StewardRequeue(ctx context.Context, listed record.Job, request record.StewardRequeueRequest) (record.Job, bool, error)
	RecordMerge(ctx context.Context, jobID, by, user, login string, number int, head string) (record.Job, error)
	RecordMergeSent(ctx context.Context, jobID, by, user, login string, number int, head string) (record.Job, error)

	// Linked jobs and issues
	ChildJobs(ctx context.Context, parentID string) ([]record.Job, error)
	OwesTriggers(ctx context.Context, jobID string) (bool, error)
	ForgeIssue(ctx context.Context, job record.Job) (string, int, bool, error)
	IssueRef(ctx context.Context, job record.Job) (string, error)
	IssueRefIn(ctx context.Context, job record.Job, repo string) (string, error)

	// The outbox
	Outbox
	OweComment(ctx context.Context, jobID, key string, message record.IssueMessage) error

	// The clock and the observer of the store
	Now() time.Time
	// Observe replaces the last observer, and it comes before the first use of the store.
	Observe(observer record.Observer)
}

type shippingCheck interface {
	StillShipping(ctx context.Context, listed record.Job) (bool, error)
}

// Outbox gives a row to one worker at a time, until the hold of its claim ends.
type Outbox interface {
	ClaimDeliveries(ctx context.Context, kind string, now time.Time, hold time.Duration, limit int) ([]record.Delivery, error)
	MarkDelivered(ctx context.Context, row record.Delivery) error
	RetryDelivery(ctx context.Context, row record.Delivery, failure string, next time.Time) error
	DropDelivery(ctx context.Context, row record.Delivery, reason string) error
}
