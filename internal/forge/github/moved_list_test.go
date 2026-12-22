package github

import (
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/labeltracker"
)

func paged(items []map[string]any) [][]map[string]any {
	return [][]map[string]any{items[:pageSize], items[pageSize:]}
}

func setPages(github *fakegh.GitHub, list string, pages [][]map[string]any) {
	for index, items := range pages {
		github.SetPage(list, index+1, items...)
	}
}

func numberedIssues(from, to int) []map[string]any {
	var found []map[string]any
	for number := from; number <= to; number++ {
		found = append(found, labelledIssue(number, since.Add(time.Duration(number)*time.Second)))
	}
	return found
}

func numberedComments(from, to int) []map[string]any {
	var found []map[string]any
	for id := from; id <= to; id++ {
		found = append(found, map[string]any{"id": id, "body": "Reply", "user": person(7, "alice"), "issue_url": "https://api.github.com/repos/owner/repo/issues/5", "created_at": since.Add(time.Duration(id) * time.Second)})
	}
	return found
}

func TestGitHubIssuesReadEveryIssueWhenTheListMoves(t *testing.T) {
	for _, test := range []struct {
		name          string
		before, after []map[string]any
		want          int
	}{
		{"an update moves the first issue to the end", numberedIssues(1, pageSize+2), append(numberedIssues(2, pageSize+2), labelledIssue(1, since.Add(time.Hour))), pageSize + 2},
		{"the only issue of the last page moves up", numberedIssues(1, pageSize+1), numberedIssues(2, pageSize+1), pageSize},
	} {
		t.Run(test.name, func(t *testing.T) {
			github := fakegh.Install(t, "jidoka-bot")
			setPages(github, "issues", paged(test.before))
			github.ChangePagesAfter("issues", 1, paged(test.after)...)
			found, more, err := issues{client: New(nil).client}.Labelled(t.Context(), repo, "jidoka", since)
			if err != nil || more || len(found) != test.want {
				t.Fatalf("read %d issues, more = %v, %v; want %d", len(found), more, err, test.want)
			}
			if !slices.ContainsFunc(found, func(issue labeltracker.Issue) bool { return issue.Number == pageSize+1 }) {
				t.Fatalf("the read skipped issue %d", pageSize+1)
			}
		})
	}
}

func TestGitHubIssuesReadEveryCommentWhenOneIsDeleted(t *testing.T) {
	for _, last := range []int{pageSize + 1, pageSize + 2} {
		github := fakegh.Install(t, "jidoka-bot")
		setPages(github, "comments", paged(numberedComments(1, last)))
		github.ChangePagesAfter("comments", 1, paged(numberedComments(2, last))...)
		found, err := issues{client: New(nil).client}.Comments(t.Context(), repo, since, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		var got, want []string
		for _, comment := range found {
			got = append(got, comment.ID)
		}
		for id := 2; id <= last; id++ {
			want = append(want, strconv.Itoa(id))
		}
		if !slices.Equal(got, want) {
			t.Fatalf("comments = %q, want %q", got, want)
		}
	}
}

func TestGitHubIssuesReadWhoLabelledLastWhenACommentIsDeleted(t *testing.T) {
	github, issues, _ := newIssues(t)
	github.SetPage("issues", 1, labelledIssue(5, since.Add(time.Hour)))
	timeline := []map[string]any{labelled("labeled", 7, "jidoka", 1)}
	for second := 2; second <= pageSize; second++ {
		timeline = append(timeline, map[string]any{"event": "commented", "actor": person(7, "alice"), "created_at": since.Add(time.Duration(second) * time.Second)})
	}
	timeline = append(timeline, labelled("labeled", 11, "jidoka", pageSize+1))
	setPages(github, "timeline-5", paged(timeline))
	github.ChangePagesAfter("timeline-5", 1, paged(slices.Delete(slices.Clone(timeline), 1, 2))...)
	assignments, err := issues.Assignments(t.Context(), since)
	if err != nil {
		t.Fatal(err)
	}
	if len(assignments) != 1 || assignments[0].Actor.ID != "11" {
		t.Fatalf("assignments = %+v, want one that account 11 gave", assignments)
	}
}

func TestGitHubIssuesFailWhenTheListMovesDuringEachRead(t *testing.T) {
	github, issues, _ := newIssues(t)
	last := pageSize + 20
	setPages(github, "issues", paged(numberedIssues(1, last)))
	for first := 2; first <= 10; first++ {
		github.ChangePagesAfter("issues", 1, paged(numberedIssues(first, last))...)
	}
	if assignments, err := issues.Assignments(t.Context(), since); !forge.IsTransient(err) || assignments != nil {
		t.Fatalf("read %d assignments, %v; want only a transient error", len(assignments), err)
	}
}

func TestReviewCommentsReadEveryTextWhenAListMoves(t *testing.T) {
	text := func(id int) map[string]any {
		at := since.Add(time.Duration(id) * time.Second)
		return map[string]any{"id": id, "user": person(7, "alice"), "state": "COMMENTED", "body": "Text", "submitted_at": at, "created_at": at}
	}
	var texts []map[string]any
	for id := 1; id <= pageSize+2; id++ {
		texts = append(texts, text(id))
	}
	for list, kind := range map[string]forge.CommentKind{"reviews-7": forge.CommentReview, "review-comments-7": forge.CommentDiff, "issue-comments-7": forge.CommentConversation} {
		for _, last := range []int{pageSize + 1, pageSize + 2} {
			t.Run(fmt.Sprintf("%s to %d", list, last), func(t *testing.T) {
				github := fakegh.Install(t, "jidoka-bot")
				setPages(github, list, paged(texts[:last]))
				github.ChangePagesAfter(list, 1, paged(texts[1:last])...)
				comments, err := New(nil).ReviewComments(t.Context(), repo, 7)
				if err != nil {
					t.Fatal(err)
				}
				var got, want []string
				for _, comment := range comments {
					got = append(got, comment.ID)
				}
				for id := 2; id <= last; id++ {
					want = append(want, forge.CommentID(kind, int64(id)))
				}
				if !slices.Equal(got, want) {
					t.Fatalf("comments = %q, want %q", got, want)
				}
			})
		}
	}
}

func TestReviewCommentsFailWhenAListMovesDuringEachRead(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	last := pageSize + 20
	setPages(github, "issue-comments-7", paged(numberedComments(1, last)))
	for first := 2; first <= 10; first++ {
		github.ChangePagesAfter("issue-comments-7", 1, paged(numberedComments(first, last))...)
	}
	if comments, err := New(nil).ReviewComments(t.Context(), repo, 7); !forge.IsTransient(err) || comments != nil {
		t.Fatalf("read %d comments, %v; want only a transient error", len(comments), err)
	}
}

func TestReviewCommentsReadOnPastAShortPage(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	setPages(github, "issue-comments-7", [][]map[string]any{numberedComments(1, 3), numberedComments(4, 5)})
	if comments, err := New(nil).ReviewComments(t.Context(), repo, 7); err != nil || len(comments) != 5 {
		t.Fatalf("read %d comments, %v; want 5", len(comments), err)
	}
}
