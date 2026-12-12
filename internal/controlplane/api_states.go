package controlplane

import (
	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// names maps the strings the store and the runners keep to the enum values the
// API sends. Every string-to-enum conversion in the API goes through one of the
// tables below, so a state the store adds is one line here.
type names[N ~string, E ~int32] []struct {
	name  N
	value E
}

// value is the enum value for a stored name, or fallback for a name the table
// does not list.
func (table names[N, E]) value(name N, fallback E) E {
	for _, entry := range table {
		if entry.name == name {
			return entry.value
		}
	}
	return fallback
}

// name is the stored name for an enum value, and false for a value the table
// does not list.
func (table names[N, E]) name(value E) (N, bool) {
	for _, entry := range table {
		if entry.value == value {
			return entry.name, true
		}
	}
	return "", false
}

// jobStates is the one table from the store's job states to JobState. A
// job the store calls working is queued or running by whether a run is
// running, so those two are listed by the names the store's list filter uses
// for them. A state this table does not list is a failure.
var jobStates = names[jobs.State, jidokav1.JobState]{
	{"queued", jidokav1.JobState_JOB_STATE_QUEUED},
	{"running", jidokav1.JobState_JOB_STATE_RUNNING},
	{jobs.Waiting, jidokav1.JobState_JOB_STATE_WAITING},
	{jobs.PRReady, jidokav1.JobState_JOB_STATE_PR_READY},
	{jobs.Done, jidokav1.JobState_JOB_STATE_DONE},
	{jobs.Failed, jidokav1.JobState_JOB_STATE_FAILED},
	{jobs.Cancelled, jidokav1.JobState_JOB_STATE_CANCELLED},
}

// jobStateOf is the API's name for a job in state. running says a run of it is
// running.
func jobStateOf(state jobs.State, running bool) jidokav1.JobState {
	name := state
	if name == jobs.Working {
		name = "queued"
		if running {
			name = "running"
		}
	}
	return jobStates.value(name, jidokav1.JobState_JOB_STATE_FAILED)
}

var runStates = names[runs.State, jidokav1.RunState]{
	{runs.Queued, jidokav1.RunState_RUN_STATE_QUEUED},
	{runs.Running, jidokav1.RunState_RUN_STATE_RUNNING},
	{runs.Waiting, jidokav1.RunState_RUN_STATE_WAITING},
	{runs.Succeeded, jidokav1.RunState_RUN_STATE_SUCCEEDED},
	{runs.Failed, jidokav1.RunState_RUN_STATE_FAILED},
	{runs.Cancelled, jidokav1.RunState_RUN_STATE_CANCELLED},
	{runs.TimedOut, jidokav1.RunState_RUN_STATE_TIMED_OUT},
	{runs.Interrupted, jidokav1.RunState_RUN_STATE_INTERRUPTED},
}

// stepStates names the states a step is in, as a runner reports them and as
// the control plane works out the rest. A runner leaves the state empty for a
// step it did not record, which is STEP_STATE_UNSPECIFIED.
var stepStates = names[string, jidokav1.StepState]{
	{"pending", jidokav1.StepState_STEP_STATE_PENDING},
	{"running", jidokav1.StepState_STEP_STATE_RUNNING},
	{"succeeded", jidokav1.StepState_STEP_STATE_SUCCEEDED},
	{"failed", jidokav1.StepState_STEP_STATE_FAILED},
	{runnerv1.StageSkipped, jidokav1.StepState_STEP_STATE_SKIPPED},
	{runnerv1.StageWaiting, jidokav1.StepState_STEP_STATE_WAITING},
	{string(jobs.Approved), jidokav1.StepState_STEP_STATE_APPROVED},
	{string(jobs.Denied), jidokav1.StepState_STEP_STATE_DENIED},
	{string(jobs.TimedOut), jidokav1.StepState_STEP_STATE_TIMED_OUT},
	{"cancelled", jidokav1.StepState_STEP_STATE_CANCELLED},
	{"held", jidokav1.StepState_STEP_STATE_HELD},
	{"unknown", jidokav1.StepState_STEP_STATE_UNKNOWN},
}

// stepState is a step's state. A name the table does not list is unknown.
func stepState(name string) jidokav1.StepState {
	if name == "" {
		return jidokav1.StepState_STEP_STATE_UNSPECIFIED
	}
	return stepStates.value(name, jidokav1.StepState_STEP_STATE_UNKNOWN)
}

// stepKinds are the kinds of step a runner reports.
var stepKinds = names[string, jidokav1.StepKind]{
	{"step", jidokav1.StepKind_STEP_KIND_COMMAND},
	{"gate", jidokav1.StepKind_STEP_KIND_GATE},
	{"trigger", jidokav1.StepKind_STEP_KIND_TRIGGER},
}

var gateDecisions = names[jobs.GateDecision, jidokav1.GateDecision]{
	{jobs.Approved, jidokav1.GateDecision_GATE_DECISION_APPROVED},
	{jobs.Denied, jidokav1.GateDecision_GATE_DECISION_DENIED},
	{jobs.TimedOut, jidokav1.GateDecision_GATE_DECISION_TIMED_OUT},
}

var pullRequestStates = names[jobs.PRState, jidokav1.PullRequestState]{
	{jobs.PROpen, jidokav1.PullRequestState_PULL_REQUEST_STATE_OPEN},
	{jobs.PRMerged, jidokav1.PullRequestState_PULL_REQUEST_STATE_MERGED},
	{jobs.PRClosed, jidokav1.PullRequestState_PULL_REQUEST_STATE_CLOSED},
}

// mergeDecisions and mergeRisks are what the merge gate's agent writes. One
// that says something else is unspecified.
var mergeDecisions = names[string, jidokav1.MergeDecision]{
	{"approve", jidokav1.MergeDecision_MERGE_DECISION_APPROVE},
	{"human_review", jidokav1.MergeDecision_MERGE_DECISION_HUMAN_REVIEW},
}

var mergeRisks = names[string, jidokav1.MergeRisk]{
	{"low", jidokav1.MergeRisk_MERGE_RISK_LOW},
	{"medium", jidokav1.MergeRisk_MERGE_RISK_MEDIUM},
	{"high", jidokav1.MergeRisk_MERGE_RISK_HIGH},
}

var historyKinds = names[string, jidokav1.HistoryKind]{
	{jobstore.EntryRequest, jidokav1.HistoryKind_HISTORY_KIND_REQUEST},
	{jobstore.EntryComment, jidokav1.HistoryKind_HISTORY_KIND_COMMENT},
	{jobstore.EntryReview, jidokav1.HistoryKind_HISTORY_KIND_REVIEW},
	{jobstore.EntryCI, jidokav1.HistoryKind_HISTORY_KIND_CI},
	{jobstore.EntryReport, jidokav1.HistoryKind_HISTORY_KIND_REPORT},
	{jobstore.EntryMessage, jidokav1.HistoryKind_HISTORY_KIND_MESSAGE},
}

var factoryFileStatuses = names[string, jidokav1.FactoryFileStatus]{
	{string(factory.FileCurrent), jidokav1.FactoryFileStatus_FACTORY_FILE_STATUS_CURRENT},
	{string(factory.FileCustomized), jidokav1.FactoryFileStatus_FACTORY_FILE_STATUS_CUSTOMIZED},
	{string(factory.FileOutdated), jidokav1.FactoryFileStatus_FACTORY_FILE_STATUS_OUTDATED},
	{string(factory.FileEdited), jidokav1.FactoryFileStatus_FACTORY_FILE_STATUS_EDITED},
	{string(factory.FileMissing), jidokav1.FactoryFileStatus_FACTORY_FILE_STATUS_MISSING},
}

// isolations are the levels a runner gives and a pipeline needs, by their
// names in the runner protocol.
var isolations = names[string, jidokav1.Isolation]{
	{runnerv1.IsolationNone.String(), jidokav1.Isolation_ISOLATION_NONE},
	{runnerv1.IsolationProcess.String(), jidokav1.Isolation_ISOLATION_PROCESS},
	{runnerv1.IsolationContainer.String(), jidokav1.Isolation_ISOLATION_CONTAINER},
	{runnerv1.IsolationGVisor.String(), jidokav1.Isolation_ISOLATION_GVISOR},
	{runnerv1.IsolationMicroVM.String(), jidokav1.Isolation_ISOLATION_MICROVM},
}

// neededIsolation is the API's name for a level runs wait for, which is
// unspecified when they need none, since every runner gives that.
func neededIsolation(level runnerv1.Isolation) jidokav1.Isolation {
	if level == runnerv1.IsolationNone {
		return jidokav1.Isolation_ISOLATION_UNSPECIFIED
	}
	return isolations.value(level.String(), jidokav1.Isolation_ISOLATION_UNSPECIFIED)
}

// authMethods are how a caller signed in.
var authMethods = names[string, jidokav1.AuthMethod]{
	{identity.AuthMethodToken, jidokav1.AuthMethod_AUTH_METHOD_TOKEN},
	{identity.AuthMethodGitHub, jidokav1.AuthMethod_AUTH_METHOD_GITHUB},
	{authMethodProxy, jidokav1.AuthMethod_AUTH_METHOD_PROXY},
}

// userRoles are the roles a person has.
var userRoles = names[string, jidokav1.UserRole]{
	{identity.UserRoleAdmin, jidokav1.UserRole_USER_ROLE_ADMIN},
	{identity.UserRoleMember, jidokav1.UserRole_USER_ROLE_MEMBER},
	{identity.UserRoleViewer, jidokav1.UserRole_USER_ROLE_VIEWER},
}

// tokenRoles are what a token is for. A token from before roles, which has none,
// is for both.
var tokenRoles = names[string, jidokav1.TokenRole]{
	{identity.RoleOperator, jidokav1.TokenRole_TOKEN_ROLE_OPERATOR},
	{identity.RoleRunner, jidokav1.TokenRole_TOKEN_ROLE_RUNNER},
	{identity.RoleAll, jidokav1.TokenRole_TOKEN_ROLE_ANY},
}

// tokenScopes are how much an operator token may do. The store keeps full as no
// scope, which is also what a runner token has, so a runner token is told apart
// by its role, in tokenMessage.
var tokenScopes = names[string, jidokav1.TokenScope]{
	{identity.ScopeRead, jidokav1.TokenScope_TOKEN_SCOPE_READ},
	{identity.ScopeRun, jidokav1.TokenScope_TOKEN_SCOPE_RUN},
	{identity.ScopeAll, jidokav1.TokenScope_TOKEN_SCOPE_FULL},
}
