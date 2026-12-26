package jobs

import (
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
)

func TestTheInboxHasWhatNeedsAPersonAndWhatFailedInTheLastSevenDays(t *testing.T) {
	const week = 7 * 24 * time.Hour
	for _, state := range States {
		for _, waits := range []bool{false, true} {
			for _, age := range []time.Duration{0, week, week + time.Second, 52 * week} {
				want := GroupOf(state, waits) == GroupNeedsPerson || state == Failed && age <= week
				job := Job{State: state, UpdatedAt: now.Add(-age)}
				if got := job.InInbox(waits, now); got != want {
					t.Errorf("a job that is %s, waits for checks = %v, and changed %s ago: in the inbox = %v, want %v", state, waits, age, got, want)
				}
			}
		}
	}
}

func TestAFailureThatAPersonCanRepairLeavesTheInboxLikeEachOther(t *testing.T) {
	for name, job := range map[string]Job{
		"a held push":         {PushHeld: &PushHeld{Step: "publish"}},
		"a job over budget":   {OverBudget: &runnerv1.OverBudget{}},
		"any other failure":   {},
		"an automation's job": {Automation: true},
	} {
		job.State = Failed
		job.UpdatedAt = now.Add(-FailedInInbox)
		if !job.InInbox(false, now) {
			t.Errorf("%s is not in the inbox after exactly 7 days", name)
		}
		if job.InInbox(false, now.Add(time.Second)) {
			t.Errorf("%s is in the inbox after 7 days and a second", name)
		}
	}
}

func TestTheInboxStartsWithTheLongestWaitAndEndsWithTheOldestFailure(t *testing.T) {
	ago := func(hours int) *time.Time { return at(now.Add(-time.Duration(hours) * time.Hour)) }
	changed := *ago(0)
	order := []struct {
		name string
		job  Job
	}{
		{"a gate that waits for 9 days", Job{State: Waiting, UpdatedAt: changed, Gate: &Gate{WaitingSince: ago(9 * 24)}}},
		{"a pull request that is open for 8 days", Job{State: PRReady, UpdatedAt: changed, PRStateAt: ago(8 * 24)}},
		{"a gate that waits for 5 hours", Job{State: Waiting, UpdatedAt: changed, Gate: &Gate{WaitingSince: ago(5)}}},
		{"a pull request with no time, that changed 4 hours ago", Job{State: PRReady, UpdatedAt: *ago(4)}},
		{"a gate with no time, that changed 3 hours ago", Job{State: Waiting, UpdatedAt: *ago(3)}},
		{"a pull request that is open for 2 hours", Job{State: PRReady, UpdatedAt: changed, PRStateAt: ago(2)}},
		{"a failure of an hour ago", Job{State: Failed, UpdatedAt: *ago(1)}},
		{"a failure of 6 hours ago, with an older pull request", Job{State: Failed, UpdatedAt: *ago(6), PRStateAt: ago(100)}},
		{"a failure of 6 days ago", Job{State: Failed, UpdatedAt: *ago(6 * 24)}},
	}
	for i, one := range order {
		for j, other := range order {
			got := CompareInInbox(one.job, other.job)
			if (got < 0) != (i < j) || (got > 0) != (i > j) {
				t.Errorf("CompareInInbox(%s, %s) = %d, want the sign of %d", one.name, other.name, got, i-j)
			}
		}
	}
}
