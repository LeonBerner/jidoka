package github

import (
	"slices"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/forge"
)

func at(hour, minute int) time.Time { return time.Date(2026, 11, 20, hour, minute, 0, 0, time.UTC) }

func TestReviewCommentsReadReviewsTheDiffAndTheConversationOldestFirst(t *testing.T) {
	github := fakegh.Install(t, "bot")
	person := map[string]any{"login": "alice", "type": "User"}
	app := map[string]any{"login": "jidoka[bot]", "type": "Bot"}
	github.SetReviews(7,
		map[string]any{"user": person, "state": "CHANGES_REQUESTED", "body": "Wrap the error.", "html_url": "https://github.com/owner/repo/pull/7#pullrequestreview-1", "submitted_at": "2026-11-20T10:03:00Z"},
		map[string]any{"user": person, "state": "APPROVED", "body": "", "submitted_at": "2026-11-20T10:05:00Z"},
		map[string]any{"user": person, "state": "PENDING", "body": "A draft only its author sees."},
	)
	github.SetReviewComments(7,
		map[string]any{"user": person, "body": "Use errors.Is here.", "path": "main.go", "html_url": "https://github.com/owner/repo/pull/7#discussion_r2", "created_at": "2026-11-20T10:01:00Z"},
	)
	github.SetIssueComments(7,
		map[string]any{"user": app, "body": "Merge gate: low risk.", "html_url": "https://github.com/owner/repo/pull/7#issuecomment-3", "created_at": "2026-11-20T10:02:00Z"},
		map[string]any{"user": nil, "body": "From an account that is gone.", "html_url": "https://github.com/owner/repo/pull/7#issuecomment-4", "created_at": "2026-11-20T10:04:00Z"},
	)
	comments, err := New(nil).ReviewComments(t.Context(), repo, 7)
	if err != nil {
		t.Fatal(err)
	}
	want := []forge.ReviewComment{
		{Login: "alice", Body: "Use errors.Is here.", URL: "https://github.com/owner/repo/pull/7#discussion_r2", Path: "main.go", At: at(10, 1)},
		{Login: "jidoka[bot]", Bot: true, Body: "Merge gate: low risk.", URL: "https://github.com/owner/repo/pull/7#issuecomment-3", At: at(10, 2)},
		{Login: "alice", Body: "Wrap the error.", URL: "https://github.com/owner/repo/pull/7#pullrequestreview-1", At: at(10, 3)},
		{Body: "From an account that is gone.", URL: "https://github.com/owner/repo/pull/7#issuecomment-4", At: at(10, 4)},
	}
	if !slices.EqualFunc(comments, want, sameComment) {
		t.Fatalf("comments = %+v\nwant %+v", comments, want)
	}
}

func TestPullCommitsNameTheirAuthors(t *testing.T) {
	github := fakegh.Install(t, "bot")
	commit := func(message, date string) map[string]any {
		return map[string]any{"message": message, "committer": map[string]any{"date": date}}
	}
	github.SetCommits(7,
		map[string]any{"sha": "aaa", "html_url": "https://github.com/owner/repo/commit/aaa", "author": map[string]any{"login": "jidoka[bot]", "type": "Bot"}, "commit": commit("Add the feature", "2026-11-20T10:00:00Z")},
		map[string]any{"sha": "bbb", "html_url": "https://github.com/owner/repo/commit/bbb", "author": map[string]any{"login": "alice", "type": "User"}, "commit": commit("Wrap the error", "2026-11-20T11:00:00Z")},
		map[string]any{"sha": "ccc", "author": nil, "commit": commit("From an email no account has", "2026-11-20T12:00:00Z")},
	)
	commits, err := New(nil).PullCommits(t.Context(), repo, 7)
	if err != nil {
		t.Fatal(err)
	}
	want := []forge.Commit{
		{SHA: "aaa", Login: "jidoka[bot]", Bot: true, At: at(10, 0), Message: "Add the feature", URL: "https://github.com/owner/repo/commit/aaa"},
		{SHA: "bbb", Login: "alice", At: at(11, 0), Message: "Wrap the error", URL: "https://github.com/owner/repo/commit/bbb"},
		{SHA: "ccc", At: at(12, 0), Message: "From an email no account has"},
	}
	if !slices.EqualFunc(commits, want, sameCommit) {
		t.Fatalf("commits = %+v\nwant %+v", commits, want)
	}
}

func TestReviewCommentsAndCommitsClassifyFailures(t *testing.T) {
	github := fakegh.Install(t, "bot")
	github.FailOn("pulls/7/comments", "gh: Not Found (HTTP 404)")
	if _, err := New(nil).ReviewComments(t.Context(), repo, 7); !forge.IsNotFound(err) {
		t.Fatalf("ReviewComments: %v, want not found", err)
	}
	github.FailOn("pulls/7/commits", "gh: Server Error (HTTP 502)")
	if _, err := New(nil).PullCommits(t.Context(), repo, 7); !forge.IsTransient(err) {
		t.Fatalf("PullCommits: %v, want transient", err)
	}
}

func sameComment(a, b forge.ReviewComment) bool {
	return a.At.Equal(b.At) && a.Login == b.Login && a.Bot == b.Bot && a.Body == b.Body && a.URL == b.URL && a.Path == b.Path
}

func sameCommit(a, b forge.Commit) bool {
	return a.At.Equal(b.At) && a.SHA == b.SHA && a.Login == b.Login && a.Bot == b.Bot && a.Message == b.Message && a.URL == b.URL
}
