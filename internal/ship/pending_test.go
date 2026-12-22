package ship

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
)

func pendingCheck(name, link string) forge.Check {
	return forge.Check{Name: name, State: forge.CheckPending, Link: link}
}

func pullWith(t *testing.T, checks ...forge.Check) (*forgetest.Pull, forge.Pull) {
	t.Helper()
	pull, on := queuedPull(t)
	pull.Queue, pull.Checks = false, checks
	return pull, on
}

func lookOn(t *testing.T, on forge.Pull, watch Watch, now time.Time) Look {
	t.Helper()
	got, err := LookOnce(t.Context(), on, watch, now)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func waitOn(t *testing.T, on forge.Pull, watch Watch, now time.Time) Watch {
	t.Helper()
	got := lookOn(t, on, watch, now)
	if got.Outcome != Waiting {
		t.Fatalf("look at %s = %+v, want it to wait", now.Sub(start), got)
	}
	return got.Watch
}

func TestLookLeavesItOpenWhenACheckStaysPendingPastTheLimit(t *testing.T) {
	for _, hold := range []string{"", "auto-merge is off"} {
		pull, on := pullWith(t, pendingCheck("build", "https://ci/1"), forge.Check{Name: "lint", State: forge.CheckPass})
		watch := waitOn(t, on, Watch{Hold: hold, Since: start, Head: "head"}, start)
		watch = waitOn(t, on, watch, start.Add(PendingLimit-time.Second))
		got := lookOn(t, on, watch, start.Add(PendingLimit))
		if got.Outcome != LeftOpen || got.Steward != nil || len(pull.Merged) != 0 || got.Message != `Left open: check "build" stayed pending for 12 hours: https://ci/1. https://github.com/o/r/pull/7` {
			t.Fatalf("hold %q: look = %+v, merged %v", hold, got, pull.Merged)
		}
	}
}

func TestLookMeasuresTheLimitFromTheFirstLookThatSawTheCheckPending(t *testing.T) {
	pull, on := pullWith(t, pendingCheck("build", ""))
	watch := waitOn(t, on, Watch{Since: start, Head: "head"}, start)
	pull.Checks = append(pull.Checks, pendingCheck("deploy", ""))
	watch = waitOn(t, on, watch, start.Add(time.Hour))
	pull.Checks[0].State = forge.CheckPass
	watch = waitOn(t, on, watch, start.Add(PendingLimit))
	got := lookOn(t, on, watch, start.Add(PendingLimit+time.Hour))
	if got.Outcome != LeftOpen || got.Message != `Left open: check "deploy" stayed pending for 12 hours. https://github.com/o/r/pull/7` {
		t.Fatalf("look = %+v", got)
	}
}

func TestLookStartsANewClockWhenTheRunOfACheckChanges(t *testing.T) {
	first := pendingCheck("build", "https://ci/1")
	for name, between := range map[string][]forge.Check{
		"a new link":                        nil,
		"the same link, after it passed":    {{Name: "build", State: forge.CheckPass, Link: "https://ci/1"}, pendingCheck("other", "")},
		"the same link, after it went away": {pendingCheck("other", "")},
	} {
		t.Run(name, func(t *testing.T) {
			pull, on := pullWith(t, first)
			watch := waitOn(t, on, Watch{Since: start, Head: "head"}, start)
			again := start.Add(PendingLimit - time.Hour)
			if between == nil {
				pull.Checks = []forge.Check{pendingCheck("build", "https://ci/2")}
			} else {
				pull.Checks = between
				watch = waitOn(t, on, watch, again.Add(-time.Minute))
				pull.Checks = []forge.Check{first}
			}
			watch = waitOn(t, on, watch, again)
			watch = waitOn(t, on, watch, again.Add(PendingLimit-time.Second))
			if got := lookOn(t, on, watch, again.Add(PendingLimit)); got.Outcome != LeftOpen {
				t.Fatalf("look past the new clock = %+v", got)
			}
		})
	}
}

func TestLookKeepsAClockForEachOfTwoChecksWithOneName(t *testing.T) {
	pull, on := pullWith(t, pendingCheck("build", "https://ci/1"))
	watch := waitOn(t, on, Watch{Since: start, Head: "head"}, start)
	pull.Checks = []forge.Check{pendingCheck("build", "https://ci/2"), pendingCheck("build", "https://ci/1")}
	watch = waitOn(t, on, watch, start.Add(time.Hour))
	want := []PendingCheck{{Name: "build", Link: "https://ci/1", Since: start}, {Name: "build", Link: "https://ci/2", Since: start.Add(time.Hour)}}
	if !slices.Equal(watch.Pending, want) {
		t.Fatalf("clocks = %+v, want %+v", watch.Pending, want)
	}
	got := lookOn(t, on, watch, start.Add(PendingLimit))
	if got.Outcome != LeftOpen || got.Message != `Left open: check "build" stayed pending for 12 hours: https://ci/1. https://github.com/o/r/pull/7` {
		t.Fatalf("look = %+v", got)
	}
}

func TestAStuckCheckNeverHidesAFailedOne(t *testing.T) {
	pull, on := pullWith(t, pendingCheck("build", ""), pendingCheck("test", ""))
	watch := waitOn(t, on, Watch{Since: start, Head: "head"}, start)
	pull.Checks[1].State = forge.CheckFail
	got := lookOn(t, on, watch, start.Add(PendingLimit))
	if got.Outcome != CheckFailed || got.Steward == nil || got.Steward.Check != "test" {
		t.Fatalf("look = %+v", got)
	}
	// The watch goes with the fix run, and a check that runs again must start
	// a new clock.
	if slices.ContainsFunc(got.Watch.Pending, func(clock PendingCheck) bool { return clock.Name == "test" }) {
		t.Fatalf("the failed check kept its clock: %+v", got.Watch.Pending)
	}
}

func TestALookThatFindsNothingNewLeavesTheWatchAsItWas(t *testing.T) {
	pull, on := pullWith(t, pendingCheck("build", ""), pendingCheck("test", ""))
	encode := func(watch Watch) string {
		body, err := json.Marshal(watch)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	watch := waitOn(t, on, Watch{Since: start, Head: "head"}, start)
	before := encode(watch)
	slices.Reverse(pull.Checks)
	if after := encode(waitOn(t, on, watch, start.Add(time.Minute))); after != before {
		t.Fatalf("watch = %s, want %s", after, before)
	}
}
