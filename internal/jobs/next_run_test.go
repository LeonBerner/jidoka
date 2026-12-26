package jobs

import (
	"errors"
	"testing"
	"time"
)

func TestAJobQueuesARunOnlyWhenOneIsDue(t *testing.T) {
	past, later := now.Add(-time.Second), now.Add(time.Second)
	for _, test := range []struct {
		name   string
		job    Job
		active int
		want   error
	}{
		{"works with no run", Job{State: Working}, 0, nil},
		{"has an active run", Job{State: Working}, 1, ErrNoRunDue},
		{"waits to retry", Job{State: Working, RetryAt: &later}, 0, ErrNoRunDue},
		{"retries at this moment", Job{State: Working, RetryAt: &now}, 0, nil},
		{"waited to retry", Job{State: Working, RetryAt: &past}, 0, nil},
		{"has an active run after its wait", Job{State: Working, RetryAt: &past}, 1, ErrNoRunDue},
		{"waits at a gate", Job{State: Waiting}, 0, ErrNotWorking},
		{"is in review", Job{State: PRReady}, 0, ErrNotWorking},
		{"was cancelled beside its run", Job{State: Cancelled}, 1, ErrNotWorking},
	} {
		if err := test.job.MayQueueRun(test.active, now); !errors.Is(err, test.want) {
			t.Errorf("a job that %s: err = %v, want %v", test.name, err, test.want)
		}
	}
}
