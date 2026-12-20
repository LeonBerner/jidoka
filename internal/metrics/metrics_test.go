package metrics

import (
	"strings"
	"testing"
)

func TestAMetricTakesOnlyTheLabelsJidokaAllows(t *testing.T) {
	for _, label := range []string{"job_id", "run_id", "branch", "user", "error", "repo"} {
		if err := Check("jidoka_runs_queued", false, []string{label}); err == nil || !strings.Contains(err.Error(), label) {
			t.Errorf("label %q: err = %v, want it refused", label, err)
		}
	}
	if err := Check("jidoka_runners_online", false, []string{"isolation"}); err != nil {
		t.Errorf("isolation: %v", err)
	}
	if err := Check("jidoka_runners_online", false, []string{"isolation", "isolation"}); err == nil {
		t.Error("a label twice was allowed")
	}
}

func TestAMetricsNameSaysItIsJidokasAndWhetherItCounts(t *testing.T) {
	for _, bad := range []struct {
		name    string
		counter bool
	}{
		{"runs_queued", false},
		{"jidoka_Runs", false},
		{"jidoka_runs_", false},
		{"jidoka_runs_lost", true},
		{"jidoka_runs_queued_total", false},
	} {
		if err := Check(bad.name, bad.counter, nil); err == nil {
			t.Errorf("%q (counter %v) was allowed", bad.name, bad.counter)
		}
	}
	if err := Check("jidoka_runs_lost_total", true, nil); err != nil {
		t.Error(err)
	}
}

func TestDiscardChecksWhatItIsGiven(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("Discard made a gauge labelled by job_id")
		}
	}()
	Discard.Gauge("jidoka_runs_queued", "help", "job_id")
}
