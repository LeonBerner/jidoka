package runs

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"testing"
)

var update = flag.Bool("update", false, "rewrite testdata/decide.golden from Decide")

// TestDecideMatchesTheGoldenTable runs every event against a run in every
// state and compares the results with testdata/decide.golden. Run with
// -update to rewrite it, then read the diff: it is the change in behavior.
func TestDecideMatchesTheGoldenTable(t *testing.T) {
	var out bytes.Buffer
	fmt.Fprintln(&out, "# Every run state against every event, from Decide. Rewrite with -update.")
	events := []Event{Claimed{}, Cancel{}, QueueTimedOut{}, LeaseLost{}}
	for _, reported := range append(States[:len(States):len(States)], "lost") {
		events = append(events, Ended{Reported: reported}, Ended{Reported: reported, Turn: true})
	}
	runs := []Run{}
	for _, state := range States {
		runs = append(runs, Run{State: state})
		if state == Running {
			runs = append(runs, Run{State: Running, CancelRequested: true})
		}
	}
	for _, run := range runs {
		name := string(run.State)
		if run.CancelRequested {
			name += " (cancel requested)"
		}
		fmt.Fprintf(&out, "\n## %s\n", name)
		for _, event := range events {
			next, err := Decide(run, event)
			var illegal *IllegalError
			switch {
			case errors.As(err, &illegal):
				fmt.Fprintf(&out, "%s | %s | illegal\n", name, event)
			case next.CancelRequested && !run.CancelRequested:
				fmt.Fprintf(&out, "%s | %s | -> %s, cancel requested\n", name, event, next.State)
			default:
				fmt.Fprintf(&out, "%s | %s | -> %s\n", name, event, next.State)
			}
		}
	}

	path := "testdata/decide.golden"
	if *update {
		if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/runs -update)", err)
	}
	if !bytes.Equal(out.Bytes(), want) {
		t.Errorf("Decide no longer matches %s. If the change is intended, run go test ./internal/runs -update and review the diff.", path)
	}
}

// A local runner that starts again reports the runs it lost as cancelled, and
// so does one that is stopped. Nobody cancelled the job, so it retries as one
// whose runner was lost.
func TestARunItsRunnerCancelledByItselfIsInterrupted(t *testing.T) {
	ended := Ended{Reported: Cancelled, Turn: true}
	if next, err := Decide(Run{State: Running}, ended); err != nil || next.State != Interrupted {
		t.Errorf("nobody cancelled the job: state = %s, err = %v, want %s", next.State, err, Interrupted)
	}
	if next, err := Decide(Run{State: Running, CancelRequested: true}, ended); err != nil || next.State != Cancelled {
		t.Errorf("someone cancelled the run: state = %s, err = %v, want %s", next.State, err, Cancelled)
	}
}

func TestShouldStop(t *testing.T) {
	cases := []struct {
		run        Run
		jobWorking bool
		want       bool
	}{
		{Run{State: Running}, true, false},
		{Run{State: Running}, false, true},
		{Run{State: Running, CancelRequested: true}, true, true},
	}
	for _, c := range cases {
		if got := c.run.ShouldStop(c.jobWorking); got != c.want {
			t.Errorf("%+v.ShouldStop(%v) = %v, want %v", c.run, c.jobWorking, got, c.want)
		}
	}
}
