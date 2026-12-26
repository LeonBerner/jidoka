package controlplane

import (
	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/identity"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/runs"
)

type names[N ~string, E ~int32] []struct {
	name  N
	value E
}

func (table names[N, E]) value(name N, fallback E) E {
	for _, entry := range table {
		if entry.name == name {
			return entry.value
		}
	}
	return fallback
}

func (table names[N, E]) name(value E) (N, bool) {
	for _, entry := range table {
		if entry.value == value {
			return entry.name, true
		}
	}
	return "", false
}

// The store calls a job working while it is queued or running. This table uses
// the names of the store's list filter for those two states.
var jobStates = names[jobs.State, tsunev1.JobState]{
	{"queued", tsunev1.JobState_JOB_STATE_QUEUED},
	{"running", tsunev1.JobState_JOB_STATE_RUNNING},
	{jobs.Waiting, tsunev1.JobState_JOB_STATE_WAITING},
	{jobs.PRReady, tsunev1.JobState_JOB_STATE_PR_READY},
	{jobs.Done, tsunev1.JobState_JOB_STATE_DONE},
	{jobs.Failed, tsunev1.JobState_JOB_STATE_FAILED},
	{jobs.Cancelled, tsunev1.JobState_JOB_STATE_CANCELLED},
}

func jobStateOf(state jobs.State, running bool) tsunev1.JobState {
	name := state
	if name == jobs.Working {
		name = "queued"
		if running {
			name = "running"
		}
	}
	return jobStates.value(name, tsunev1.JobState_JOB_STATE_FAILED)
}

var runStates = names[runs.State, tsunev1.RunState]{
	{runs.Queued, tsunev1.RunState_RUN_STATE_QUEUED},
	{runs.Running, tsunev1.RunState_RUN_STATE_RUNNING},
	{runs.Waiting, tsunev1.RunState_RUN_STATE_WAITING},
	{runs.Succeeded, tsunev1.RunState_RUN_STATE_SUCCEEDED},
	{runs.Failed, tsunev1.RunState_RUN_STATE_FAILED},
	{runs.Cancelled, tsunev1.RunState_RUN_STATE_CANCELLED},
	{runs.TimedOut, tsunev1.RunState_RUN_STATE_TIMED_OUT},
	{runs.Interrupted, tsunev1.RunState_RUN_STATE_INTERRUPTED},
}

var stepStates = names[string, tsunev1.StepState]{
	{"pending", tsunev1.StepState_STEP_STATE_PENDING},
	{"running", tsunev1.StepState_STEP_STATE_RUNNING},
	{"succeeded", tsunev1.StepState_STEP_STATE_SUCCEEDED},
	{"failed", tsunev1.StepState_STEP_STATE_FAILED},
	{runnerv1.StageSkipped, tsunev1.StepState_STEP_STATE_SKIPPED},
	{runnerv1.StageWaiting, tsunev1.StepState_STEP_STATE_WAITING},
	{string(jobs.Approved), tsunev1.StepState_STEP_STATE_APPROVED},
	{string(jobs.Denied), tsunev1.StepState_STEP_STATE_DENIED},
	{string(jobs.TimedOut), tsunev1.StepState_STEP_STATE_TIMED_OUT},
	{"cancelled", tsunev1.StepState_STEP_STATE_CANCELLED},
	{"held", tsunev1.StepState_STEP_STATE_HELD},
	{"unknown", tsunev1.StepState_STEP_STATE_UNKNOWN},
}

func stepState(name string) tsunev1.StepState {
	if name == "" {
		return tsunev1.StepState_STEP_STATE_UNSPECIFIED
	}
	return stepStates.value(name, tsunev1.StepState_STEP_STATE_UNKNOWN)
}

var stepKinds = names[string, tsunev1.StepKind]{
	{"step", tsunev1.StepKind_STEP_KIND_COMMAND},
	{"gate", tsunev1.StepKind_STEP_KIND_GATE},
	{"trigger", tsunev1.StepKind_STEP_KIND_TRIGGER},
}

var gateDecisions = names[jobs.GateDecision, tsunev1.GateDecision]{
	{jobs.Approved, tsunev1.GateDecision_GATE_DECISION_APPROVED},
	{jobs.Denied, tsunev1.GateDecision_GATE_DECISION_DENIED},
	{jobs.TimedOut, tsunev1.GateDecision_GATE_DECISION_TIMED_OUT},
	{jobs.SentBack, tsunev1.GateDecision_GATE_DECISION_SENT_BACK},
}

var pullRequestStates = names[jobs.PRState, tsunev1.PullRequestState]{
	{jobs.PROpen, tsunev1.PullRequestState_PULL_REQUEST_STATE_OPEN},
	{jobs.PRMerged, tsunev1.PullRequestState_PULL_REQUEST_STATE_MERGED},
	{jobs.PRClosed, tsunev1.PullRequestState_PULL_REQUEST_STATE_CLOSED},
}

var mergeDecisions = names[string, tsunev1.MergeDecision]{
	{"approve", tsunev1.MergeDecision_MERGE_DECISION_APPROVE},
	{"human_review", tsunev1.MergeDecision_MERGE_DECISION_HUMAN_REVIEW},
}

var mergeRisks = names[string, tsunev1.MergeRisk]{
	{"low", tsunev1.MergeRisk_MERGE_RISK_LOW},
	{"medium", tsunev1.MergeRisk_MERGE_RISK_MEDIUM},
	{"high", tsunev1.MergeRisk_MERGE_RISK_HIGH},
}

var historyKinds = names[string, tsunev1.HistoryKind]{
	{record.EntryRequest, tsunev1.HistoryKind_HISTORY_KIND_REQUEST},
	{record.EntryComment, tsunev1.HistoryKind_HISTORY_KIND_COMMENT},
	{record.EntryReview, tsunev1.HistoryKind_HISTORY_KIND_REVIEW},
	{record.EntryCI, tsunev1.HistoryKind_HISTORY_KIND_CI},
	{record.EntryReport, tsunev1.HistoryKind_HISTORY_KIND_REPORT},
	{record.EntryMessage, tsunev1.HistoryKind_HISTORY_KIND_MESSAGE},
}

var factoryFileStatuses = names[string, tsunev1.FactoryFileStatus]{
	{string(factory.FileCurrent), tsunev1.FactoryFileStatus_FACTORY_FILE_STATUS_CURRENT},
	{string(factory.FileCustomized), tsunev1.FactoryFileStatus_FACTORY_FILE_STATUS_CUSTOMIZED},
	{string(factory.FileOutdated), tsunev1.FactoryFileStatus_FACTORY_FILE_STATUS_OUTDATED},
	{string(factory.FileEdited), tsunev1.FactoryFileStatus_FACTORY_FILE_STATUS_EDITED},
	{string(factory.FileMissing), tsunev1.FactoryFileStatus_FACTORY_FILE_STATUS_MISSING},
}

var isolations = names[string, tsunev1.Isolation]{
	{runnerv1.IsolationNone.String(), tsunev1.Isolation_ISOLATION_NONE},
	{runnerv1.IsolationProcess.String(), tsunev1.Isolation_ISOLATION_PROCESS},
	{runnerv1.IsolationContainer.String(), tsunev1.Isolation_ISOLATION_CONTAINER},
	{runnerv1.IsolationGVisor.String(), tsunev1.Isolation_ISOLATION_GVISOR},
	{runnerv1.IsolationMicroVM.String(), tsunev1.Isolation_ISOLATION_MICROVM},
}

func neededIsolation(level runnerv1.Isolation) tsunev1.Isolation {
	if level == runnerv1.IsolationNone {
		return tsunev1.Isolation_ISOLATION_UNSPECIFIED
	}
	return isolations.value(level.String(), tsunev1.Isolation_ISOLATION_UNSPECIFIED)
}

var authMethods = names[string, tsunev1.AuthMethod]{
	{identity.AuthMethodToken, tsunev1.AuthMethod_AUTH_METHOD_TOKEN},
	{identity.AuthMethodGitHub, tsunev1.AuthMethod_AUTH_METHOD_GITHUB},
	{authMethodProxy, tsunev1.AuthMethod_AUTH_METHOD_PROXY},
}

var userRoles = names[string, tsunev1.UserRole]{
	{identity.UserRoleAdmin, tsunev1.UserRole_USER_ROLE_ADMIN},
	{identity.UserRoleMember, tsunev1.UserRole_USER_ROLE_MEMBER},
	{identity.UserRoleViewer, tsunev1.UserRole_USER_ROLE_VIEWER},
}

var tokenRoles = names[string, tsunev1.TokenRole]{
	{identity.RoleOperator, tsunev1.TokenRole_TOKEN_ROLE_OPERATOR},
	{identity.RoleRunner, tsunev1.TokenRole_TOKEN_ROLE_RUNNER},
	{identity.RoleAll, tsunev1.TokenRole_TOKEN_ROLE_ANY},
	{identity.RoleForge, tsunev1.TokenRole_TOKEN_ROLE_FORGE},
}

var tokenScopes = names[string, tsunev1.TokenScope]{
	{identity.ScopeRead, tsunev1.TokenScope_TOKEN_SCOPE_READ},
	{identity.ScopeRun, tsunev1.TokenScope_TOKEN_SCOPE_RUN},
	{identity.ScopeAll, tsunev1.TokenScope_TOKEN_SCOPE_FULL},
}
