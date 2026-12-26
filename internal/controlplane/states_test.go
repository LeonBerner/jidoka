package controlplane

import (
	"testing"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/jobs"
)

func TestJobStateFollowsTheJob(t *testing.T) {
	for _, test := range []struct {
		state   string
		running bool
		want    tsunev1.JobState
	}{
		{string(jobs.Working), false, tsunev1.JobState_JOB_STATE_QUEUED},
		{string(jobs.Working), true, tsunev1.JobState_JOB_STATE_RUNNING},
		{string(jobs.Waiting), false, tsunev1.JobState_JOB_STATE_WAITING},
		{string(jobs.PRReady), false, tsunev1.JobState_JOB_STATE_PR_READY},
		{string(jobs.Done), false, tsunev1.JobState_JOB_STATE_DONE},
		{string(jobs.Failed), false, tsunev1.JobState_JOB_STATE_FAILED},
		{string(jobs.Cancelled), false, tsunev1.JobState_JOB_STATE_CANCELLED},
	} {
		if got := jobStateOf(jobs.State(test.state), test.running); got != test.want {
			t.Errorf("%s running=%v = %s, want %s", test.state, test.running, got, test.want)
		}
	}
}
