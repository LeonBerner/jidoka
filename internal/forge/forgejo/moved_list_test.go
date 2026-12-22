package forgejo

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
	"github.com/LeonBerner/jidoka/internal/forge"
)

// afterFirstPage makes change once, right after the server answers with page 1
// of the list whose path ends with list.
func (p *tracking) afterFirstPage(list string, change func()) {
	done := false
	p.afterEachFirstPage(list, func() {
		if !done {
			done = true
			change()
		}
	})
}

func (p *tracking) afterEachFirstPage(list string, change func()) {
	p.server.Update(func() {
		p.server.MaxResponseItems = 2
		p.server.Answered = func(r *http.Request) {
			if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, list) && r.URL.Query().Get("page") == "1" {
				change()
			}
		}
	})
}

func TestForgejoIssuesReadEveryIssueWhenOneCloses(t *testing.T) {
	// With three issues, the last page holds one issue, and the close empties it.
	for _, count := range []int{3, 4} {
		p := newTracking(t)
		var want []string
		var newest *fakeforgejo.Issue
		for i := range count {
			issue, reference := p.labelled("Issue "+strconv.Itoa(i), "alice", i+1)
			newest = issue
			want = append(want, reference)
		}
		p.afterFirstPage("/issues", func() { newest.Closed = true })
		assignments, err := p.tracker.Assignments(t.Context(), p.start)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, assignment := range assignments {
			got = append(got, assignment.Issue)
		}
		if want = want[:count-1]; !slices.Equal(got, want) {
			t.Fatalf("assignments = %q, want %q", got, want)
		}
	}
}

func TestForgejoIssuesReadEveryCommentWhenOneIsDeleted(t *testing.T) {
	for _, count := range []int{3, 4} {
		p := newTracking(t)
		issue, _ := p.labelled("Ship it", "alice", 1)
		var want []string
		for i := range count {
			body := "Reply " + strconv.Itoa(i)
			p.server.Comment(issue, "alice", body, p.at(i+1))
			want = append(want, body)
		}
		p.afterFirstPage("/issues/comments", func() { issue.Comments = issue.Comments[1:] })
		replies, err := p.tracker.Replies(t.Context(), p.start, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, reply := range replies {
			got = append(got, reply.Body)
		}
		if want = want[1:]; !slices.Equal(got, want) {
			t.Fatalf("replies = %q, want %q", got, want)
		}
	}
}

func TestForgejoIssuesReadWhoLabelledLastWhenTheTimelineMoves(t *testing.T) {
	p := newTracking(t)
	issue, _ := p.labelled("Fix the toasts", "alice", 1)
	p.server.Label(issue, "alice", "bug", false, p.at(2))
	p.server.Label(issue, "eve", trigger, false, p.at(3))
	// The fake's timeline holds only label events, so one of another label
	// stands in for the comment that someone deletes.
	p.afterFirstPage("/timeline", func() { issue.Events = slices.Delete(issue.Events, 1, 2) })
	if got := p.actors(t)["Fix the toasts"]; got != userID("eve") {
		t.Fatalf("actor = %q, want eve, who put the label on last", got)
	}
}

func TestForgejoIssuesFailWhenTheListMovesDuringEachRead(t *testing.T) {
	p := newTracking(t)
	for i := range 20 {
		p.labelled("Issue "+strconv.Itoa(i), "alice", i+1)
	}
	newest := 20
	p.afterEachFirstPage("/issues", func() {
		p.app.Issues[newest].Closed = true
		newest--
	})
	if assignments, err := p.tracker.Assignments(t.Context(), p.start); !forge.IsTransient(err) || assignments != nil {
		t.Fatalf("read %d assignments, %v; want only a transient error", len(assignments), err)
	}
}

func reviewed(server *fakeforgejo.Server, pull *fakeforgejo.Pull, count int) {
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	server.Update(func() {
		server.MaxResponseItems = 2
		for id := 1; id <= count; id++ {
			pull.Reviews = append(pull.Reviews, fakeforgejo.Review{ID: id, Login: "alice", State: "COMMENT", Body: "Text", SubmittedAt: at.Add(time.Duration(id) * time.Second)})
		}
	})
}

func deleteFirstReview(server *fakeforgejo.Server, pull *fakeforgejo.Pull, times int) {
	server.Update(func() {
		server.Answered = func(r *http.Request) {
			if times > 0 && strings.HasSuffix(r.URL.Path, "/reviews") && r.URL.Query().Get("page") == "1" {
				times--
				pull.Reviews = pull.Reviews[1:]
			}
		}
	})
}

func TestReviewCommentsReadEveryTextWhenAListMoves(t *testing.T) {
	for _, count := range []int{3, 4} {
		server, app := newServer(t)
		pull := server.AddPull(app, "jidoka/j_1", "main")
		reviewed(server, pull, count)
		deleteFirstReview(server, pull, 1)
		comments, err := newForge(server).ReviewComments(t.Context(), repo, pull.Number)
		if err != nil {
			t.Fatal(err)
		}
		var got, want []string
		for _, comment := range comments {
			got = append(got, comment.ID)
		}
		for id := 2; id <= count; id++ {
			want = append(want, forge.CommentID(forge.CommentReview, int64(id)))
		}
		if !slices.Equal(got, want) {
			t.Fatalf("comments = %q, want %q", got, want)
		}
	}
}

func TestReviewCommentsFailWhenAListMovesDuringEachRead(t *testing.T) {
	server, app := newServer(t)
	pull := server.AddPull(app, "jidoka/j_1", "main")
	reviewed(server, pull, 20)
	deleteFirstReview(server, pull, 10)
	if comments, err := newForge(server).ReviewComments(t.Context(), repo, pull.Number); !forge.IsTransient(err) || comments != nil {
		t.Fatalf("read %d comments, %v; want only a transient error", len(comments), err)
	}
}
