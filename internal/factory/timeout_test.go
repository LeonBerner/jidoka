package factory

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func withTimeouts(pipeline, queue, step, idle, gate string) map[string]string {
	return aPipeline(fmt.Sprintf(`description: Timeouts.
timeout: %s
queue_timeout: %s
steps:
  - name: build
    run: "true"
    timeout: %s
    idle_timeout: %s
  - name: approve
    gate:
      message: Go?
      timeout: %s
  - name: deploy
    run: "true"
`, pipeline, queue, step, idle, gate))
}

func TestATimeoutUnderOneSecondIsRefused(t *testing.T) {
	for _, value := range []string{"500us", "999ms"} {
		for _, test := range []struct {
			field string
			files map[string]string
		}{
			{"timeout", withTimeouts(value, "1s", "1s", "1s", "1s")},
			{"queue_timeout", withTimeouts("1s", value, "1s", "1s", "1s")},
			{"step build: timeout", withTimeouts("1s", "1s", value, "1s", "1s")},
			{"step build: idle_timeout", withTimeouts("1s", "1s", "1s", value, "1s")},
			{"step approve: gate.timeout", withTimeouts("1s", "1s", "1s", "1s", value)},
		} {
			t.Run(test.field+" "+value, func(t *testing.T) {
				want := fmt.Sprintf(": %s must be a duration of 1s or more, such as 30m, not %q", test.field, value)
				if _, err := FromSources(test.files); err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("FromSources() err = %v, want one that says %q", err, want)
				}
			})
		}
	}
}

func TestATimeoutOfOneSecondLoads(t *testing.T) {
	loaded, err := FromSources(withTimeouts("1s", "1s", "1s", "1s", "1s"))
	if err != nil {
		t.Fatal(err)
	}
	pipeline, _ := loaded.Pipeline("default")
	if pipeline.Timeout != time.Second || pipeline.QueueTimeout != time.Second {
		t.Fatalf("timeout = %s and queue_timeout = %s, want 1s for both", pipeline.Timeout, pipeline.QueueTimeout)
	}
}
