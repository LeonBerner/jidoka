package jobs

import (
	"errors"
	"testing"
)

func TestAJobIsDeletedOnlyWhenNothingOfItGoesOn(t *testing.T) {
	refusedIn := map[State]map[bool]error{
		Working:   {false: ErrStillWorking, true: ErrStillWorking},
		Waiting:   {false: ErrStillWorking, true: ErrStillWorking},
		PRReady:   {false: nil, true: ErrWaitsForChecks},
		Done:      {false: nil, true: nil},
		Failed:    {false: nil, true: nil},
		Cancelled: {false: nil, true: nil},
	}
	for _, state := range States {
		refused, known := refusedIn[state]
		if !known {
			t.Errorf("the test says nothing about a job that is %s", state)
		}
		for _, waits := range []bool{false, true} {
			if err := (Job{State: state}).MayDelete(0, waits); !errors.Is(err, refused[waits]) {
				t.Errorf("a job that is %s, waits for checks = %v: err = %v, want %v", state, waits, err, refused[waits])
			}
			if err := (Job{State: state}).MayDelete(1, waits); !errors.Is(err, ErrStillWorking) {
				t.Errorf("a job that is %s with an active run, waits for checks = %v: err = %v, want %v", state, waits, err, ErrStillWorking)
			}
		}
	}
}
