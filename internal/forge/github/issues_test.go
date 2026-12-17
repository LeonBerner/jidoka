package github

import (
	"bytes"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/forge/labeltracker"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

var since = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func newIssues(t *testing.T) (*fakegh.GitHub, *labeltracker.Tracker, *bytes.Buffer) {
	t.Helper()
	github := fakegh.Install(t, "jidoka-bot")
	log := &bytes.Buffer{}
	issues, err := NewIssues(nil, labeltracker.Options{Repositories: []string{"owner/repo"}, Label: "jidoka", InProgressLabel: "jidoka: working", Assignee: "jidoka-bot", Log: log})
	if err != nil {
		t.Fatal(err)
	}
	return github, issues, log
}

func person(id int, login string) map[string]any { return map[string]any{"id": id, "login": login} }

func labelled(event string, id int, label string, seconds int) map[string]any {
	return map[string]any{"event": event, "actor": person(id, "someone"), "label": map[string]any{"name": label}, "created_at": since.Add(time.Duration(seconds) * time.Second)}
}

// Who gave an issue to Jidoka, and who put each label on, is read from the
// issue's timeline by account ID: labeled puts a label on, unlabeled takes it
// off, and the last event wins. Pull requests and closed issues are no
// assignments, and a timeline longer than Jidoka reads fails closed.
func TestGitHubIssuesReadWhoLabelledAnIssue(t *testing.T) {
	github, issues, _ := newIssues(t)
	jidoka := []map[string]any{{"name": "Jidoka"}, {"name": "pipeline:fast"}}
	github.SetPage("issues", 1,
		map[string]any{"number": 5, "state": "open", "title": "Fix the toasts", "body": "Details", "user": person(3, "opener"), "html_url": "https://github.com/owner/repo/issues/5", "labels": jidoka, "updated_at": since.Add(time.Minute)},
		map[string]any{"number": 6, "state": "open", "title": "A pull request", "labels": jidoka, "pull_request": map[string]any{"url": "x"}, "updated_at": since.Add(time.Minute)},
		map[string]any{"number": 7, "state": "closed", "title": "Closed", "labels": jidoka, "updated_at": since.Add(time.Minute)},
		map[string]any{"number": 8, "state": "open", "title": "Busy", "labels": jidoka, "updated_at": since.Add(time.Minute)},
		map[string]any{"number": 9, "state": "open", "title": "Came off last", "labels": jidoka, "updated_at": since.Add(time.Minute)},
	)
	github.SetPage("timeline-5", 1,
		labelled("labeled", 7, "jidoka", 1), labelled("unlabeled", 7, "jidoka", 2), labelled("labeled", 11, "jidoka", 3),
		labelled("labeled", 12, "pipeline:fast", 3), map[string]any{"event": "commented", "created_at": since},
	)
	busy := make([]map[string]any, pageSize)
	for i := range busy {
		busy[i] = labelled("labeled", 11, "bug", 1)
	}
	github.SetPage("timeline-8", 0, busy...)
	github.SetPage("timeline-9", 1, labelled("labeled", 7, "jidoka", 1), labelled("unlabeled", 7, "jidoka", 2))

	assignments, err := issues.Assignments(t.Context(), since)
	if err != nil {
		t.Fatal(err)
	}
	if len(assignments) != 3 {
		t.Fatalf("assignments = %+v", assignments)
	}
	got := assignments[0]
	if got.Key != "github:owner/repo#5" || got.Issue != "owner/repo#5" || got.Repo != "owner/repo" || got.URL != "https://github.com/owner/repo/issues/5" || got.Title != "Fix the toasts" ||
		got.Actor != (tracker.User{ID: "11"}) || got.Author != (tracker.User{ID: "3"}) || got.Text != tracker.TextSame || !got.GivenAt.Equal(since.Add(3*time.Second)) || !slices.Equal(got.Labels, []tracker.Label{{Name: "Jidoka", By: tracker.User{ID: "11"}}, {Name: "pipeline:fast", By: tracker.User{ID: "12"}}}) {
		t.Fatalf("assignment = %+v", got)
	}
	if busy, off := assignments[1], assignments[2]; busy.Issue != "owner/repo#8" || busy.Actor.ID != "" || off.Issue != "owner/repo#9" || off.Actor.ID != "" {
		t.Fatalf("a timeline too long to read gave %+v, one whose label came off last %+v", busy, off)
	}
	calls := strings.Join(github.Calls(), "\n")
	for _, want := range []string{"repos/owner/repo/issues?direction=asc&labels=jidoka&page=1&per_page=100&since=2026-12-01T09%3A00%3A00Z&sort=updated&state=open", "issues/8/timeline?page=20&per_page=100"} {
		if !strings.Contains(calls, want) {
			t.Fatalf("calls lack %q:\n%s", want, calls)
		}
	}
	if strings.Contains(calls, "page=21") {
		t.Fatalf("read past the last page:\n%s", calls)
	}
}

// Replies are read from the repository's comments: a person's comment on an
// issue of Jidoka's, by account ID. Jidoka's own comments carry its marker,
// and a backlog longer than Jidoka reads is ErrTooManyReplies.
func TestGitHubIssuesReadRepliesFromTheRepositorysComments(t *testing.T) {
	github, issues, _ := newIssues(t)
	github.SetPage("issues", 1, map[string]any{"number": 5, "state": "open", "labels": []map[string]any{{"name": "jidoka"}}})
	comment := func(id int, issue, body string, seconds int) map[string]any {
		return map[string]any{"id": id, "body": body, "user": person(7, "alice"), "issue_url": "https://api.github.com/repos/owner/repo/issues/" + issue, "created_at": since.Add(time.Duration(seconds) * time.Second)}
	}
	github.SetPage("comments", 1, comment(1001, "5", "Use the mock clock.", 1), comment(1002, "5", "Jidoka started a job.\n\n<!-- jidoka -->", 2), comment(1003, "9", "Not Jidoka's.", 3))
	replies, err := issues.Replies(t.Context(), since, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	want := []tracker.Reply{{Key: "github:owner/repo#5", ID: "1001", Issue: "owner/repo#5", Author: tracker.User{ID: "7"}, Body: "Use the mock clock.", CreatedAt: since.Add(time.Second)}}
	if !slices.Equal(replies, want) {
		t.Fatalf("replies = %+v", replies)
	}
	if calls := strings.Join(github.Calls(), "\n"); !strings.Contains(calls, "repos/owner/repo/issues/comments?direction=asc&page=1&per_page=100&since=2026-12-01T09%3A00%3A00Z&sort=created") {
		t.Fatalf("calls:\n%s", calls)
	}

	backlog := make([]map[string]any, pageSize)
	for i := range backlog {
		backlog[i] = comment(i, "5", "More.", 1)
	}
	github.SetPage("comments", 0, backlog...)
	for page := 1; page <= maxReplyPages; page++ {
		github.SetPage("comments", page, backlog...)
	}
	if _, err := issues.Replies(t.Context(), since, time.Time{}); !errors.Is(err, tracker.ErrTooManyReplies) {
		t.Fatalf("err = %v, want ErrTooManyReplies", err)
	}
}

// What a job does to its issue is what GitHub receives: the start opens it,
// labels it, assigns Jidoka and sets its status; a failure takes the
// in-progress label off and sets Todo; the merge takes the labels off and
// closes it as completed. An issue GitHub no longer has drops out of States.
func TestGitHubIssuesFollowAJob(t *testing.T) {
	github, issues, _ := newIssues(t)
	github.SetIssueFields(5, map[string]any{"number": 5, "state": "open", "labels": []map[string]any{{"name": "jidoka"}},
		"assignees": []map[string]any{person(7, "alice"), person(9, "jidoka-bot")}, "status": map[string]any{"name": "In progress"}})
	ctx, reference := t.Context(), "owner/repo#5"
	steps := []func() error{
		func() error { return issues.Start(ctx, reference, "") },
		func() error { return issues.Fail(ctx, reference, "Tests failed", "") },
		func() error { return issues.Finish(ctx, reference, "") },
	}
	for _, step := range steps {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		`PATCH repos/owner/repo/issues/5 {"state":"open"}`,
		`POST repos/owner/repo/issues/5/labels {"labels":["jidoka","jidoka: working"]}`,
		`PATCH repos/owner/repo/issues/5 {"status":"In progress"}`,
		`DELETE repos/owner/repo/issues/5/labels/jidoka:%20working `,
		`PATCH repos/owner/repo/issues/5 {"status":"Todo"}`,
		`DELETE repos/owner/repo/issues/5/labels/jidoka `,
		`DELETE repos/owner/repo/issues/5/labels/jidoka:%20working `,
		`PATCH repos/owner/repo/issues/5 {"state":"closed","state_reason":"completed"}`,
		`PATCH repos/owner/repo/issues/5 {"status":"Done"}`,
	}
	var edits []string
	for _, write := range github.Writes() {
		if !strings.HasSuffix(strings.Fields(write)[1], "/comments") {
			edits = append(edits, write)
		}
	}
	if !slices.Equal(edits, want) {
		t.Fatalf("writes =\n%s\nwant\n%s", strings.Join(edits, "\n"), strings.Join(want, "\n"))
	}
	posts := github.Posted()
	if len(posts) != 3 || !strings.HasPrefix(posts[0].Body, "Jidoka started a job") || !strings.Contains(posts[1].Body, "Tests failed") ||
		!strings.HasPrefix(posts[2].Body, "Jidoka's pull request was merged") || !strings.HasSuffix(posts[2].Body, "\n\n<!-- jidoka -->") {
		t.Fatalf("posts = %+v", posts)
	}

	states, err := issues.States(ctx, []string{reference, "owner/repo#6"})
	github.RemoveIssue(6)
	if err != nil || states[reference] != (tracker.IssueState{Assigned: true, Active: true}) {
		t.Fatalf("states = %+v, %v", states, err)
	}
	if states, err := issues.States(ctx, []string{"owner/repo#6"}); err != nil || len(states) != 0 {
		t.Fatalf("states of a deleted issue = %+v, %v", states, err)
	}
}

// GitHub drops an assignee it cannot take, such as a GitHub App, without an
// error. The start reads the assignees back, logs that once and still lands.
func TestGitHubIssuesAnAssigneeGitHubDropsIsLoggedOnce(t *testing.T) {
	github, issues, log := newIssues(t)
	for _, number := range []int{1, 2} {
		github.SetIssueFields(number, map[string]any{"number": number, "state": "open", "assignees": []map[string]any{person(7, "alice")}})
		if err := issues.Start(t.Context(), "owner/repo#"+strconv.Itoa(number), ""); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Count(strings.Join(github.Writes(), "\n"), `POST repos/owner/repo/issues/1/assignees {"assignees":["jidoka-bot"]}`); got != 1 {
		t.Fatalf("writes:\n%s", strings.Join(github.Writes(), "\n"))
	}
	if got := strings.Count(log.String(), "cannot assign jidoka-bot"); got != 1 || len(github.Posted()) != 2 {
		t.Fatalf("logged %d times, posted %+v:\n%s", got, github.Posted(), log)
	}
}

// An issue's text is the same only when neither its title nor its body changed
// since the label went on.
func TestGitHubIssuesSayWhetherTheTextChangedSinceTheLabel(t *testing.T) {
	label := time.Date(2026, 11, 20, 9, 0, 10, 0, time.UTC)
	before, after := label.Add(-time.Minute), label.Add(time.Minute)
	for _, test := range []struct {
		name        string
		body, title time.Time
		want        time.Time
	}{
		{"never edited", time.Time{}, time.Time{}, time.Time{}},
		{"body edited before", before, time.Time{}, before},
		{"body edited after", after, before, after},
		{"title changed after", before, after, after},
	} {
		t.Run(test.name, func(t *testing.T) {
			github := fakegh.Install(t, "jidoka-bot")
			github.SetIssueChanged(5, test.body, test.title)
			got, err := issues{client: New(nil).client}.TextChangedAt(t.Context(), repo, 5)
			if err != nil || !got.Equal(test.want) {
				t.Fatalf("changed at %v, %v; want %v", got, err, test.want)
			}
		})
	}
	github := fakegh.Install(t, "jidoka-bot")
	github.FailOn("graphql", "gh: Server Error (HTTP 502)")
	if at, err := (issues{client: New(nil).client}).TextChangedAt(t.Context(), repo, 5); err == nil {
		t.Fatalf("changed at %v with no answer from GitHub, want an error", at)
	}
}
