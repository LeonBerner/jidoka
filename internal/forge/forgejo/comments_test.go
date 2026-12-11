package forgejo

import (
	"slices"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
	"github.com/LeonBerner/jidoka/internal/forge"
)

func TestReviewCommentsReadReviewsTheDiffAndTheConversationOldestFirst(t *testing.T) {
	server, app := newServer(t)
	pull := server.AddPull(app, "jidoka/j_1", "main")
	at := func(minute int) time.Time { return time.Date(2026, 11, 20, 10, minute, 0, 0, time.UTC) }
	server.Update(func() {
		pull.Comments = []string{"Merge gate: low risk. <!-- jidoka -->"}
		pull.Reviews = []fakeforgejo.Review{
			{Login: "alice", State: "REQUEST_CHANGES", Body: "Wrap the error.", SubmittedAt: at(3), Comments: []fakeforgejo.LineComment{
				{Path: "main.go", Body: "Use errors.Is here.", CreatedAt: at(1)},
			}},
			{Login: "alice", State: "APPROVED", SubmittedAt: at(5)},
			{Login: "bob", State: "PENDING", Body: "A draft only its author sees.", Comments: []fakeforgejo.LineComment{{Path: "main.go", Body: "Draft line."}}},
		}
		pull.Discussion = []fakeforgejo.Comment{{ID: 41, Login: "carol", Body: "Please keep the old flag.", CreatedAt: at(4)}}
	})
	comments, err := newForge(server).ReviewComments(t.Context(), repo, pull.Number)
	if err != nil {
		t.Fatal(err)
	}
	want := []forge.ReviewComment{
		{Login: "jidoka", Bot: true, Body: "Merge gate: low risk. <!-- jidoka -->"},
		{Login: "alice", Body: "Use errors.Is here.", Path: "main.go", At: at(1)},
		{Login: "alice", Body: "Wrap the error.", At: at(3)},
		{Login: "carol", Body: "Please keep the old flag.", At: at(4)},
	}
	if !slices.EqualFunc(comments, want, func(a, b forge.ReviewComment) bool {
		return a.At.Equal(b.At) && a.Login == b.Login && a.Bot == b.Bot && a.Body == b.Body && a.Path == b.Path
	}) {
		t.Fatalf("comments = %+v\nwant %+v", comments, want)
	}
	for _, comment := range comments[1:] {
		if comment.URL == "" {
			t.Fatalf("%q has no link", comment.Body)
		}
	}
}

func TestPullCommitsReadEveryPageAndNameTheirAuthors(t *testing.T) {
	server, app := newServer(t)
	pull := server.AddPull(app, "jidoka/j_1", "main")
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	var want []forge.Commit
	server.Update(func() {
		server.MaxResponseItems = 2
		for index, login := range []string{"jidoka", "alice", ""} {
			sha := string(rune('a'+index)) + "00"
			pull.Commits = append(pull.Commits, fakeforgejo.Commit{SHA: sha, Login: login, Message: "Commit " + sha, Committed: at.Add(time.Duration(index) * time.Hour)})
			want = append(want, forge.Commit{SHA: sha, Login: login, Bot: login == "jidoka", At: at.Add(time.Duration(index) * time.Hour), Message: "Commit " + sha})
		}
	})
	commits, err := newForge(server).PullCommits(t.Context(), repo, pull.Number)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.EqualFunc(commits, want, func(a, b forge.Commit) bool {
		return a.At.Equal(b.At) && a.SHA == b.SHA && a.Login == b.Login && a.Bot == b.Bot && a.Message == b.Message && a.URL != ""
	}) {
		t.Fatalf("commits = %+v\nwant %+v", commits, want)
	}
}
