package e2e

import (
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

// CUJ: a reviewer works with a job from its pull request and never opens the
// web app. A review that requests changes runs the job again with the review in
// its prompt, /jidoka stop cancels the job, and /jidoka retry runs it again.
func TestAReviewerSendsAJobBackToWorkFromItsPullRequest(t *testing.T) {
	s := startWith(t, options{claude: claudeScript})
	if _, err := s.people.ResolveGitHubLogin(t.Context(), identity.GitHubProfile{ID: "11", Login: "alice"}, "github-id:11", ""); err != nil {
		t.Fatal(err)
	}
	held := s.holdForAPerson(t)
	number := held.PRNumber
	alice := map[string]any{"id": 11, "login": "alice", "type": "User"}
	ago := func(d time.Duration) string { return time.Now().UTC().Add(-d).Format(time.RFC3339) }
	answered := func(prefix string) {
		t.Helper()
		eventually(t, "the answer "+prefix, func() bool {
			for _, post := range s.github.Posted() {
				if post.Number == number && strings.HasPrefix(post.Body, prefix) {
					return true
				}
			}
			return false
		})
	}

	s.github.SetReviews(number, map[string]any{"id": 1, "user": alice, "body": "Name the table after what it holds.", "state": "CHANGES_REQUESTED", "submitted_at": ago(5 * time.Minute)})
	s.github.SetReviewComments(number, map[string]any{"id": 2, "user": alice, "body": "This one too.", "path": "schema.sql", "line": 3, "pull_request_review_id": 1, "created_at": ago(6 * time.Minute)})
	// GitHub lets alice write from here on, so the review counts only once all
	// of it is there.
	s.github.SetAccount(11, "alice")
	s.github.SetPermission(11, "write")
	answered("Working on 2 comments from alice in ")
	if again := s.waitForState(t, held.ID, jobs.PRReady); again.PRNumber != number {
		t.Fatalf("the fix run opened pull request #%d, want it on #%d", again.PRNumber, number)
	}
	prompt := s.read(t, "prompt")
	for _, want := range []string{"Review that requests changes", "Name the table after what it holds.", "Comment on schema.sql, line 3", "This one too."} {
		if strings.Count(prompt, want) != 1 {
			t.Fatalf("the fix run's prompt does not say %q once:\n%s", want, prompt)
		}
	}

	stop := map[string]any{"id": 3, "user": alice, "body": "/jidoka stop", "created_at": ago(2 * time.Minute)}
	s.github.SetIssueComments(number, stop)
	answered("Stopped ")
	s.waitForState(t, held.ID, jobs.Cancelled)

	s.github.SetIssueComments(number, stop, map[string]any{"id": 4, "user": alice, "body": "/jidoka retry", "created_at": ago(time.Minute)})
	answered("Running ")
	s.waitForState(t, held.ID, jobs.PRReady)
}
