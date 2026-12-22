package e2e

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

func scoringClaude(output string) string {
	agent := `case "$*" in
*"Your step is to score a merged change"*)
  cat > ` + output + `/score-prompt
  git rev-parse HEAD > ` + output + `/score-head
  git diff --name-only "$JIDOKA_MERGE_SHA^" "$JIDOKA_MERGE_SHA" > ` + output + `/score-diff
  echo '{"score":4,"summary":"Small and tested."}' > "$JIDOKA_DIR/score.json"
  exit 0;;
esac
`
	return strings.Replace(claudeScript(output), "#!/bin/sh\n", "#!/bin/sh\n"+agent, 1)
}

func TestAMergedChangeIsScoredOnceAndTheScorerStartsNoJob(t *testing.T) {
	s := startWith(t, options{claude: scoringClaude, factory: func(t *testing.T, directory string) {
		writeFile(t, filepath.Join(directory, "pipelines/scored.yaml"), "description: Default steps, then a score.\nextends: default\non_merge:\n  - pipeline: score\n    sample: 1\n", 0o600)
	}})
	writeFile(t, filepath.Join(s.output, "gate"), `{"decision":"human_review","risk":"high","reason":"A person merges it."}`, 0o600)
	scored := s.createPromptJob(t, "scored", "scored", "Add a retry to the client.")
	held := s.waitForState(t, scored.Id, jobs.PRReady)

	seed := t.TempDir()
	git(t, seed, "clone", "--quiet", s.remote, ".")
	writeFile(t, filepath.Join(seed, "retry.txt"), "retry\n", 0o600)
	git(t, seed, "add", "retry.txt")
	git(t, seed, "commit", "--quiet", "-m", "Add a retry")
	git(t, seed, "push", "--quiet", "origin", "main")
	merge := git(t, seed, "rev-parse", "HEAD")
	s.github.SetMergeSHA(held.PRNumber, merge)
	if err := s.mergeFromJidoka(t, held.ID); err != nil {
		t.Fatal(err)
	}
	s.waitForState(t, held.ID, jobs.Done)

	var scorer string
	eventually(t, "the scorer job", func() bool {
		children, err := s.store.ChildJobs(t.Context(), held.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(children) == 1 {
			scorer = children[0].ID
		}
		return scorer != ""
	})
	if done := s.waitForState(t, scorer, jobs.Done); done.PRNumber != 0 {
		t.Fatalf("the scorer job opened pull request #%d", done.PRNumber)
	}

	client := jidokav1connect.NewInsightsServiceClient(http.DefaultClient, "http://"+s.address+"/api")
	response, err := client.ListScores(t.Context(), withToken(connect.NewRequest(&jidokav1.ListScoresRequest{Repository: "owner/repo", Pipeline: "scored"}), s.token))
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Msg.Scores) != 1 {
		t.Fatalf("scores = %v, want one", response.Msg.Scores)
	}
	if got := response.Msg.Scores[0]; got.JobId != held.ID || got.ScorerJobId != scorer || got.Score != 4 || got.Summary != "Small and tested." || got.Model != "sonnet" {
		t.Fatalf("score = %v", got)
	}
	for name, want := range map[string]string{"score-head": merge, "score-diff": "retry.txt", "score-prompt": "Add a retry to the client."} {
		if body, err := os.ReadFile(filepath.Join(s.output, name)); err != nil || !strings.Contains(string(body), want) {
			t.Errorf("%s = %q, err = %v, want %q in it", name, body, err, want)
		}
	}
	if children, err := s.store.ChildJobs(t.Context(), scorer); err != nil || len(children) != 0 {
		t.Fatalf("the scorer job started %+v (err=%v)", children, err)
	}
}
