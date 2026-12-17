package e2e

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

// startFromTheWebApp starts a job on repo as the web app does for a member who
// signed in: with their session's cookie and no token.
func (s *system) startFromTheWebApp(t *testing.T, member identity.User, repo string) string {
	t.Helper()
	secret, _, err := s.people.CreateUserSession(t.Context(), member.ID, "browser", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	request := connect.NewRequest(&jidokav1.CreateJobRequest{
		Key: "ui-1", Repository: repo, Pipeline: "default",
		Work: &jidokav1.CreateJobRequest_Prompt{Prompt: "Add a thing\n\nTHE REQUEST"},
	})
	request.Header().Set("Cookie", "jidoka_session="+secret)
	request.Header().Set("Sec-Fetch-Site", "same-origin")
	response, err := s.jobClient().CreateJob(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	return response.Msg.Job.Id
}

// A job a member starts from the web app names, co-credits and assigns them.
func TestAGitHubPullRequestNamesWhoStartedItsJob(t *testing.T) {
	s := startWith(t, options{claude: claudeScript})
	ana, err := s.people.ResolveGitHubLogin(t.Context(), identity.GitHubProfile{ID: "11", Login: "ana", PrimaryEmail: "ana@personal.example.test", VerifiedEmails: []string{"ana@personal.example.test"}}, "github-id:11", "")
	if err != nil {
		t.Fatal(err)
	}
	s.github.SetAccount(11, "ana")
	id := s.startFromTheWebApp(t, ana.User, "owner/repo")
	job := s.waitForState(t, id, jobs.Done)

	if body := s.github.PRBody(job.PRNumber); !strings.HasSuffix(body, "\n\nStarted by @ana from the web app · Job "+id+"\n") {
		t.Fatalf("body = %q, want it to end with who started the job", body)
	}
	if assigned := s.github.Assignees(job.PRNumber); !slices.Equal(assigned, []string{"ana"}) {
		t.Fatalf("assignees = %q, want ana once", assigned)
	}
	wantCredit(t, s.remote, job.Branch(), "ana <11+ana@users.noreply.github.com>")
}

func TestAForgejoPullRequestNamesWhoStartedItsJob(t *testing.T) {
	s, server, app := startWithForgejo(t)
	server.Update(func() { app.Statuses[""] = []fakeforgejo.Status{{Context: "ci / test", State: "success"}} })
	ana := s.linkForgejoMember(t, "ana")
	account := server.AddAccount("ana")
	server.Update(func() { app.Collaborators = map[int64]string{account: "write"} })
	id := s.startFromTheWebApp(t, ana, "forgejo.test/owner/app")
	job := s.waitForState(t, id, jobs.Done)

	server.Read(func() {
		pull := app.Pulls[0]
		if !strings.HasSuffix(pull.Body, "\n\nStarted by @ana from the web app · Job "+id+"\n") || !slices.Equal(pull.Assignees, []string{"ana"}) {
			t.Fatalf("body = %q, assignees = %q; want both to name ana", pull.Body, pull.Assignees)
		}
	})
	wantCredit(t, app.Remote, job.Branch(), "ana <ana@"+fakeforgejo.NoReplyDomain+">")
}

// A token made on the host acts for no person, so nothing names one.
func TestAPullRequestNamesNobodyWhenNoPersonStartedItsJob(t *testing.T) {
	s := startWith(t, options{claude: claudeScript})
	job := s.waitForState(t, s.runOn(t, "ui-1", "owner/repo"), jobs.Done)
	if body := s.github.PRBody(job.PRNumber); strings.Contains(body, "Started by") || len(s.github.Assignees(job.PRNumber)) != 0 {
		t.Fatalf("body = %q, assignees = %q; want nobody", body, s.github.Assignees(job.PRNumber))
	}
	wantCredit(t, s.remote, job.Branch(), "")
}

// wantCredit checks the co-authors of every commit of the branch beyond main.
func wantCredit(t *testing.T, remote, branch, want string) {
	t.Helper()
	commits := strings.Fields(git(t, remote, "rev-list", "main.."+branch))
	if len(commits) == 0 {
		t.Fatalf("%s has no commits beyond main", branch)
	}
	for _, sha := range commits {
		if got := git(t, remote, "log", "-1", "--format=%(trailers:key=Co-authored-by,valueonly,separator=%x2C)", sha); got != want {
			t.Errorf("commit %s has the co-author %q, want %q", sha, got, want)
		}
	}
}
