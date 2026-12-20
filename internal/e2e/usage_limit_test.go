package e2e

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// limitedOnce is a fake claude whose first turn Claude Code's usage limit
// stops, two seconds before it resets, and whose second turn succeeds.
func limitedOnce(output string) string {
	return `#!/bin/sh
cat > /dev/null
echo turn >> ` + output + `/turns
if [ ! -e ` + output + `/limited ]; then
  touch ` + output + `/limited
  echo "{\"type\":\"rate_limit_event\",\"rate_limit_info\":{\"status\":\"rejected\",\"resetsAt\":$(( $(date +%s) + 2 )),\"rateLimitType\":\"five_hour\"}}"
  echo '{"type":"result","subtype":"error_during_execution","is_error":true,"num_turns":1,"duration_ms":10}'
  exit 1
fi
echo '{"type":"result","subtype":"success","is_error":false,"result":"Done.","num_turns":1,"duration_ms":10,"usage":{"input_tokens":1,"output_tokens":1}}'
`
}

// A job whose agent hits its usage limit waits for the limit to reset, and it
// holds no runner while it waits. It resumes at the agent's step: the steps
// before it run once.
// The job waits a minute past the reset, so this takes about that.
func TestAJobWaitsOutAUsageLimitAndResumesAtTheAgentsStep(t *testing.T) {
	var output string
	s := startWith(t, options{
		claude: func(dir string) string { output = dir; return limitedOnce(dir) },
		// prepare writes the claude first, so output is set here.
		factory: func(t *testing.T, directory string) {
			writeFile(t, filepath.Join(directory, "pipelines", "limited.yaml"), `description: Test.
timeout: 10m
steps:
  - name: checkout
    run: checkout.sh
  - name: prepare
    run: echo ran >> `+output+`/prepared
  - name: implement
    agent: implement
`, 0o600)
		},
	})
	created := s.createPromptJob(t, "limited-1", "limited", "Add a thing")
	s.waitForState(t, created.Id, jobs.Done)

	if turns := read(t, filepath.Join(output, "turns")); strings.Count(turns, "turn") != 2 {
		t.Fatalf("turns = %q, want the agent to run twice", turns)
	}
	if prepared := read(t, filepath.Join(output, "prepared")); strings.Count(prepared, "ran") != 1 {
		t.Fatalf("prepared = %q, want the step before the agent's to run once", prepared)
	}
	entries, err := s.store.Entries(t.Context(), created.Id)
	if err != nil || !slices.ContainsFunc(entries, func(entry jobstore.Entry) bool {
		return strings.HasPrefix(entry.Body, "Claude Code hit its usage limit. Resuming at implement at ")
	}) {
		t.Fatalf("entries = %+v, err = %v; want the wait posted", entries, err)
	}
	runs, err := s.runs.ForJob(t.Context(), created.Id)
	if err != nil || len(runs) != 2 || runs[1].ResumeFromStep != "implement" || runs[1].CheckpointRunID != runs[0].ID {
		t.Fatalf("runs = %+v, err = %v; want the second to resume at implement", runs, err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
