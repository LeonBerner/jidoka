package e2e

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
	"github.com/LeonBerner/jidoka/internal/tickets"
)

const forgejoToken = "fixture-forgejo"

// startWithForgejo runs a system whose control plane has github.com, served
// by the fake gh, and forgejo.test, served by a fake Forgejo whose
// owner/app is backed by a local Git remote.
func startWithForgejo(t *testing.T) (*system, *fakeforgejo.Server, *fakeforgejo.Repo) {
	t.Helper()
	server := fakeforgejo.New(t, forgejoToken, fakeforgejo.User{Login: "jidoka", Email: "jidoka@forgejo.test"})
	app := server.AddRepo("owner", "app")
	app.Remote = newRemote(t)
	t.Setenv("FORGEJO_TOKEN", forgejoToken)
	s := startWith(t, options{claude: claudeScript, config: `
forges:
  - host: forgejo.test
    kind: forgejo
    handle: jidoka
    repositories: [owner/app]
    api_url: ` + server.APIURL() + `
    token_env: FORGEJO_TOKEN
`})
	return s, server, app
}

func (s *system) runOn(t *testing.T, key, repo string) string {
	t.Helper()
	status, body := s.call(t, http.MethodPost, "/jidoka/run", map[string]any{
		"key": key, "preset": "default", "vars": map[string]string{"repo": repo}, "prompt": "Add a thing\n\nTHE REQUEST",
	})
	var created jobView
	if err := json.Unmarshal(body, &created); err != nil || status != http.StatusCreated {
		t.Fatalf("status = %d: %s", status, body)
	}
	return created.ID
}

func (s *system) ticketView(t *testing.T, id string) tickets.Ticket {
	t.Helper()
	status, body := s.call(t, http.MethodGet, "/api/v1/tickets/"+id, nil)
	var detail struct{ Ticket tickets.Ticket }
	if err := json.Unmarshal(body, &detail); err != nil || status != http.StatusOK {
		t.Fatalf("status = %d: %s", status, body)
	}
	return detail.Ticket
}

// A job on a Forgejo repository goes the whole way: the step clones from
// Forgejo, pushes, opens the pull request with jidoka pr open, and the control
// plane waits for its pending check to pass and merges the head it saw.
func TestRunOnForgejoMergesItsPullRequest(t *testing.T) {
	s, server, app := startWithForgejo(t)
	server.Update(func() { app.Statuses[""] = []fakeforgejo.Status{{Context: "ci / test", State: "pending"}} })
	id := s.runOn(t, "forgejo:1", "forgejo.test/owner/app")

	eventually(t, "the control plane to read the pending check", func() bool {
		return slices.ContainsFunc(server.Calls(), func(call string) bool { return strings.Contains(call, "/commits/") })
	})
	if ticket, _ := s.store.Ticket(t.Context(), id); ticket.State == tickets.StateDone {
		t.Fatal("the job finished while its check was pending")
	}
	server.Update(func() { app.Statuses[""] = []fakeforgejo.Status{{Context: "ci / test", State: "success"}} })
	finished := s.waitForState(t, id, tickets.StateDone)

	if view := s.ticketView(t, id); view.PRNumber != 1 || view.PRURL != "https://forgejo.test/owner/app/pulls/1" {
		t.Fatalf("ticket = PR #%d at %q", view.PRNumber, view.PRURL)
	}
	head := git(t, app.Remote, "rev-parse", finished.Branch())
	server.Read(func() {
		if len(app.Pulls) != 1 {
			t.Fatalf("pulls = %+v", app.Pulls)
		}
		pull := app.Pulls[0]
		if pull.Head != finished.Branch() || pull.Base != "main" || pull.Title != "Use Postgres" || !strings.Contains(pull.Body, "Used Postgres") {
			t.Fatalf("pull = %+v", pull)
		}
		if !pull.Merged || pull.MergedHead != head || pull.MergeStyle != "merge" {
			t.Fatalf("pull = %+v, want merged at %s", pull, head)
		}
		// jidoka merge posted the merge gate's verdict on the pull request.
		if len(pull.Comments) == 0 || !strings.Contains(strings.Join(pull.Comments, "\n"), "Low-risk change covered by tests.") {
			t.Fatalf("comments = %q", pull.Comments)
		}
	})
	if author := git(t, app.Remote, "log", "-1", "--format=%ae", finished.Branch()); author != "jidoka@forgejo.test" {
		t.Fatalf("pushed commit author = %s", author)
	}
	environment := s.read(t, "env")
	for _, want := range []string{"JIDOKA_REPO=forgejo.test/owner/app", "JIDOKA_FORGE_KIND=forgejo", "JIDOKA_FORGE_HOST=forgejo.test", "JIDOKA_FORGE_API_URL=" + server.APIURL(), "JIDOKA_FORGE_TOKEN=" + forgejoToken} {
		if !strings.Contains(environment, want) {
			t.Fatalf("missing %s in:\n%s", want, environment)
		}
	}
	if strings.Contains(environment, "GH_TOKEN=") {
		t.Fatalf("a Forgejo step got gh's token:\n%s", environment)
	}
	if calls := s.github.Calls(); len(calls) != 0 {
		t.Fatalf("a Forgejo job reached GitHub: %q", calls)
	}
}

// One control plane with both forges sends each job to its own.
func TestEachRepositoryReachesItsOwnForge(t *testing.T) {
	s, server, app := startWithForgejo(t)
	server.Update(func() { app.Statuses[""] = []fakeforgejo.Status{{Context: "ci / test", State: "success"}} })
	forgejoJob := s.runOn(t, "forgejo:1", "forgejo.test/owner/app")
	s.waitForState(t, forgejoJob, tickets.StateDone)
	forgejoCalls := len(server.Calls())

	githubJob := s.runOn(t, "github:1", "owner/repo")
	s.waitForState(t, githubJob, tickets.StateDone)

	if view := s.ticketView(t, githubJob); view.PRURL != "https://github.com/owner/repo/pull/7" {
		t.Fatalf("GitHub job's PR = %q", view.PRURL)
	}
	if merged := s.github.Merged(); !slices.Equal(merged, []string{"7"}) {
		t.Fatalf("GitHub merged = %q", merged)
	}
	if calls := server.Calls(); len(calls) != forgejoCalls {
		t.Fatalf("the GitHub job reached Forgejo: %q", calls[forgejoCalls:])
	}
	if view := s.ticketView(t, forgejoJob); view.PRURL != "https://forgejo.test/owner/app/pulls/1" {
		t.Fatalf("Forgejo job's PR = %q", view.PRURL)
	}
	server.Read(func() {
		if len(app.Pulls) != 1 || !app.Pulls[0].Merged {
			t.Fatalf("Forgejo pulls = %+v", app.Pulls)
		}
	})
}

// A labelled Forgejo issue goes the whole way: an allowed person's label
// starts the job, its pull request merges, and the issue links the pull
// request and closes.
func TestLabelledForgejoIssueEndsClosedWithItsPullRequestLinked(t *testing.T) {
	server := fakeforgejo.New(t, forgejoToken, fakeforgejo.User{Login: "jidoka", Email: "jidoka@forgejo.test"})
	app := server.AddRepo("owner", "app")
	app.Remote = newRemote(t)
	app.Labels = []fakeforgejo.Label{{ID: 1, Name: "jidoka"}}
	app.Statuses[""] = []fakeforgejo.Status{{Context: "ci / test", State: "success"}}
	t.Setenv("FORGEJO_TOKEN", forgejoToken)
	s := startWith(t, options{claude: claudeScript, config: `
forges:
  - host: forgejo.test
    kind: forgejo
    handle: jidoka
    repositories: [owner/app]
    api_url: ` + server.APIURL() + `
    token_env: FORGEJO_TOKEN
    issues:
      allowed_users: [alice]
`})
	listed := func() bool {
		return slices.ContainsFunc(server.Calls(), func(call string) bool { return strings.HasPrefix(call, "GET /repos/owner/app/issues?") })
	}
	eventually(t, "the first poll of the issues", listed)

	issue := &fakeforgejo.Issue{Title: "Add a thing", Body: "THE REQUEST"}
	number := server.AddIssue(app, issue)
	server.Label(issue, "alice", "jidoka", false, time.Now().UTC())
	key := "forgejo:forgejo.test/owner/app#" + strconv.Itoa(number)
	var job tickets.Ticket
	eventually(t, "a job for the labelled issue", func() bool {
		found, err := s.store.TicketBySourceKey(t.Context(), key)
		job = found
		return err == nil
	})
	if job.Source != "forgejo" || job.Repo != "forgejo.test/owner/app" {
		t.Fatalf("job = %+v", job)
	}
	s.waitForState(t, job.ID, tickets.StateDone)
	// Finish closes the issue before it posts the closing comment, so wait
	// for both.
	eventually(t, "the issue to close with a closing comment", func() bool {
		done := false
		server.Read(func() {
			done = issue.Closed && len(issue.Comments) > 0 &&
				strings.HasPrefix(issue.Comments[len(issue.Comments)-1].Body, "Jidoka's pull request was merged.")
		})
		return done
	})

	var pull int
	var comments []string
	server.Read(func() {
		pull = app.Pulls[0].Number
		for _, comment := range issue.Comments {
			comments = append(comments, comment.Body)
		}
	})
	link := "Jidoka opened a pull request: https://forgejo.test/owner/app/pulls/" + strconv.Itoa(pull)
	if !slices.ContainsFunc(comments, func(body string) bool { return strings.HasPrefix(body, link+"\n") }) {
		t.Fatalf("comments = %q, want %q", comments, link)
	}
	if last := comments[len(comments)-1]; !strings.HasPrefix(last, "Jidoka's pull request was merged. Closing this issue.") {
		t.Fatalf("last comment = %q", last)
	}
	if calls := s.github.Calls(); len(calls) != 0 {
		t.Fatalf("a Forgejo issue reached GitHub: %q", calls)
	}
}
