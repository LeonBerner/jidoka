package controlplane

import (
	"testing"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func pausedAt(step, message string) jobs.RunEnded {
	return jobs.RunEnded{Status: runs.Waiting, Gate: &jobs.Pause{Step: step, Message: message}}
}

func TestJobStateFollowsTheJob(t *testing.T) {
	for _, test := range []struct {
		state   string
		running bool
		want    jidokav1.JobState
	}{
		{string(jobs.Working), false, jidokav1.JobState_JOB_STATE_QUEUED},
		{string(jobs.Working), true, jidokav1.JobState_JOB_STATE_RUNNING},
		{string(jobs.Waiting), false, jidokav1.JobState_JOB_STATE_WAITING},
		{string(jobs.PRReady), false, jidokav1.JobState_JOB_STATE_PR_READY},
		{string(jobs.Done), false, jidokav1.JobState_JOB_STATE_DONE},
		{string(jobs.Failed), false, jidokav1.JobState_JOB_STATE_FAILED},
		{string(jobs.Cancelled), false, jidokav1.JobState_JOB_STATE_CANCELLED},
	} {
		if got := jobStateOf(jobs.State(test.state), test.running); got != test.want {
			t.Errorf("%s running=%v = %s, want %s", test.state, test.running, got, test.want)
		}
	}
}
