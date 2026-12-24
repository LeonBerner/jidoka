package github

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/fakegh"
)

func labelledIssue(number int, updated time.Time) map[string]any {
	return map[string]any{"number": number, "state": "open", "title": "Issue " + strconv.Itoa(number), "labels": []map[string]any{{"name": "jidoka"}}, "updated_at": updated}
}

// listFrom sets the pages that GitHub answers with for the labelled issues
// updated at or after since, oldest first. The fake reads no query.
func listFrom(github *fakegh.GitHub, issues []map[string]any, since time.Time) {
	var listed []map[string]any
	for _, issue := range issues {
		if !issue["updated_at"].(time.Time).Before(since) {
			listed = append(listed, issue)
		}
	}
	for page := 1; page <= maxIssuePages+1; page++ {
		size := min(pageSize, len(listed))
		github.SetPage("issues", page, listed[:size]...)
		listed = listed[size:]
	}
}

func TestGitHubListsTheOldestEightPagesOfIssuesAndSaysThereAreMore(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	limit := maxIssuePages * pageSize
	for _, count := range []int{limit - 1, limit + 1} {
		var all []map[string]any
		for number := 1; number <= count; number++ {
			all = append(all, labelledIssue(number, since.Add(time.Duration(number)*time.Second)))
		}
		listFrom(github, all, since)
		listed, more, err := issues{client: New(nil).client}.Labelled(t.Context(), repo, "jidoka", since)
		if err != nil {
			t.Fatal(err)
		}
		want := min(count, limit)
		if len(listed) != want || listed[0].Number != 1 || listed[want-1].Number != want || more != (count > limit) {
			t.Fatalf("of %d issues, listed %d and more = %v; want the first %d", count, len(listed), more, want)
		}
	}
	if calls := strings.Join(github.Calls(), "\n"); !strings.Contains(calls, "sort=updated") || !strings.Contains(calls, "direction=asc") {
		t.Fatalf("the list does not ask for the oldest first:\n%s", calls)
	}
}

func TestGitHubIssuesReadARepliedIssueThatTheListLeftOut(t *testing.T) {
	github, issues, _ := newIssues(t)
	var all []map[string]any
	for number := 1; number <= maxIssuePages*pageSize+3; number++ {
		all = append(all, labelledIssue(number, since.Add(-time.Hour)))
	}
	listFrom(github, all, time.Time{})
	last := len(all)
	github.SetIssueFields(last, all[last-1])
	github.SetIssueFields(last-1, map[string]any{"number": last - 1, "state": "open", "labels": []map[string]any{{"name": "bug"}}})
	github.SetIssuePR(last - 2)
	comment := func(id, issue int, body string) map[string]any {
		return map[string]any{"id": id, "body": body, "user": person(7, "alice"), "issue_url": "https://api.github.com/repos/owner/repo/issues/" + strconv.Itoa(issue), "created_at": since.Add(time.Duration(id) * time.Second)}
	}
	github.SetPage("comments", 1, comment(1, 5, "On a listed issue."), comment(2, last, "On an issue past the list."), comment(3, last, "On it again."),
		comment(4, last-1, "On an issue with no label."), comment(5, last-2, "On a pull request."))
	replies, err := issues.Replies(t.Context(), since, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, reply := range replies {
		got = append(got, reply.Issue+": "+reply.Body)
	}
	past := "owner/repo#" + strconv.Itoa(last)
	if want := []string{"owner/repo#5: On a listed issue.", past + ": On an issue past the list.", past + ": On it again."}; !slices.Equal(got, want) {
		t.Fatalf("replies = %q, want %q", got, want)
	}
	reads := 0
	for _, call := range github.Calls() {
		if strings.HasSuffix(call, "repos/owner/repo/issues/"+strconv.Itoa(last)) {
			reads++
		}
	}
	if reads != 1 {
		t.Fatalf("read issue %d %d times, want once:\n%s", last, reads, strings.Join(github.Calls(), "\n"))
	}
}
