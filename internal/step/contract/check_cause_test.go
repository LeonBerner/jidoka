package contract

import (
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func TestParseCheckCauseReadsOneValidCause(t *testing.T) {
	got, err := ParseCheckCause([]byte(`{"cause":"flaky","evidence":"  TestDial timed out\n on a busy port. ","paths":["net/dial_test.go"]}`))
	if err != nil || got.Cause != runnerv1.CauseFlaky || got.Evidence != "TestDial timed out on a busy port." || !slices.Equal(got.Paths, []string{"net/dial_test.go"}) {
		t.Fatalf("ParseCheckCause = %+v, %v", got, err)
	}
	for name, body := range map[string]string{
		"an unknown cause":    `{"cause":"weather","evidence":"It rained."}`,
		"no cause":            `{"evidence":"It rained."}`,
		"no evidence":         `{"cause":"flaky","evidence":"  "}`,
		"an unknown field":    `{"cause":"flaky","evidence":"x","merge":true}`,
		"two objects":         `{"cause":"flaky","evidence":"x"}{}`,
		"a path outside":      `{"cause":"flaky","evidence":"x","paths":["../secret_test.go"]}`,
		"an absolute path":    `{"cause":"flaky","evidence":"x","paths":["/etc/passwd"]}`,
		"a path not cleaned":  `{"cause":"flaky","evidence":"x","paths":["a//b_test.go"]}`,
		"evidence too long":   `{"cause":"flaky","evidence":"` + strings.Repeat("x", runnerv1.MaxCauseEvidenceRunes+1) + `"}`,
		"not a JSON object":   `"flaky"`,
		"more than the paths": `{"cause":"flaky","evidence":"x","paths":[` + strings.Repeat(`"a_test.go",`, runnerv1.MaxCausePaths) + `"b_test.go"]}`,
	} {
		if got, err := ParseCheckCause([]byte(body)); err == nil {
			t.Errorf("%s: ParseCheckCause = %+v, want an error", name, got)
		}
	}
}
