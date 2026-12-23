package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func TestLinkedJobsAndTheirLogHideSecrets(t *testing.T) {
	const apiKey = "not-a-known-shape-0123456789"
	const leaked = "ghp_0123456789abcdefABCDEF0123456789abcd"
	request := linkedRequest("run_0123456789abcdef01234567", runnerv1.Step{Name: "plan", Run: `cat > "$JIDOKA_DIR/jobs.json" <<EOF
[{"repo": "acme/api", "title": "Use $MY_API_KEY", "prompt": "Found ` + leaked + `", "vars": {"key": "$MY_API_KEY"},
  "on_merge": [{"repo": "acme/web", "prompt": "Then $MY_API_KEY"}]}]
EOF`}, startWork)
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{
		Request: request, Root: root, Home: filepath.Join(root, "home"),
		Environment: []string{"PATH=" + os.Getenv("PATH"), "MY_API_KEY=" + apiKey},
		SecretNames: []string{"MY_API_KEY"},
	})
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	result := RunSteps(t.Context(), request, workspace, data)
	if result.State != StateSucceeded || len(result.Triggers) != 1 || len(result.Triggers[0].Jobs) != 1 {
		t.Fatalf("result = %+v", result)
	}
	job := result.Triggers[0].Jobs[0]
	if job.Repo != "acme/api" || job.Title != "Use ***" || job.Prompt != "Found ***" || job.Vars["key"] != "***" || job.OnMerge[0].Prompt != "Then ***" {
		t.Errorf("linked job = %+v", job)
	}
	for _, event := range readEvents(t, filepath.Join(data, "runs", request.RunID, "events.jsonl")) {
		if strings.Contains(event.Message, apiKey) {
			t.Errorf("the log holds the secret: %q", event.Message)
		}
	}
}

func TestAHandedOverPullRequestHidesSecrets(t *testing.T) {
	const secret = "not-a-known-shape-0123456789"
	result := RunResult{Ship: &runnerv1.Ship{
		Verdict: "accepted", Head: "sha1", MergeGateDecision: "human_review", MergeGateRisk: "high",
		MergeGateReason: "It adds " + secret, Hold: "merge gate requires human review (high risk): It adds " + secret,
	}}
	maskResult(&result, []string{secret})
	body, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), secret) {
		t.Errorf("result = %s", body)
	}
	if ship := result.Ship; ship.MergeGateReason != "It adds ***" || ship.Hold == "" || ship.Verdict != "accepted" || ship.Head != "sha1" || ship.MergeGateDecision != "human_review" {
		t.Errorf("ship = %+v", ship)
	}
}
