package jobwords

import tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"

const evalSource = "eval"

type Action int

const (
	NoAction Action = iota
	DecideGate
	DecideGateOrSendBack
	DecideHeldPush
	RunAgain
	ReviewPullRequest
)

// NextOf is what a person can do next with a job. Each client says it with its own commands or keys.
func NextOf(job *tsunev1.Job) Action {
	switch {
	case waitsAtGate(job) && job.GetGate().GetSendBackTo() != "":
		return DecideGateOrSendBack
	case waitsAtGate(job):
		return DecideGate
	case job.GetHeldPush() != nil:
		return DecideHeldPush
	case job.GetState() == tsunev1.JobState_JOB_STATE_FAILED:
		return RunAgain
	case job.GetGroup() == tsunev1.JobGroup_JOB_GROUP_NEEDS_PERSON && job.GetPullRequest() != nil && job.GetSource() != evalSource:
		return ReviewPullRequest
	}
	return NoAction
}

func waitsAtGate(job *tsunev1.Job) bool {
	return job.GetState() == tsunev1.JobState_JOB_STATE_WAITING && job.GetGate() != nil && job.GetGate().GetDecision() == tsunev1.GateDecision_GATE_DECISION_UNSPECIFIED
}
