package runnerv1

import (
	"encoding/json"
	"testing"
)

func TestOnlyAReportKeepsAnEmptyHarness(t *testing.T) {
	for want, payload := range map[string]any{
		`{"name":"a"}`:              Step{Name: "a"},
		`{"name":"a","harness":""}`: Agent{Name: "a"},
	} {
		if got, err := json.Marshal(payload); err != nil || string(got) != want {
			t.Errorf("%T = %s, err = %v, want %s", payload, got, err, want)
		}
	}
}
