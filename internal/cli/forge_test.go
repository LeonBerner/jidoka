package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
	"github.com/LeonBerner/jidoka/internal/fakegh"
)

func stepOnBranch(t *testing.T) {
	t.Helper()
	directory := t.TempDir()
	for _, args := range [][]string{{"init", "--quiet", "--initial-branch=jidoka/j_1"}} {
		command := exec.Command("git", args...)
		command.Dir = directory
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	t.Chdir(directory)
	t.Setenv("JIDOKA_REPO", "owner/repo")
	t.Setenv("JIDOKA_FORGE_KIND", "github")
	t.Setenv("JIDOKA_FORGE_TOKEN", "step-token")
	t.Setenv("JIDOKA_FORGE_API_URL", "")
	t.Setenv("JIDOKA_BASE_BRANCH", "")
	t.Setenv("JIDOKA_PR", "")
	t.Setenv("JIDOKA_ISSUE", "")
	t.Setenv("JIDOKA_STARTED_BY", "")
	t.Setenv("JIDOKA_JOB_ID", "")
	t.Setenv("JIDOKA_JOB_URL", "")
	t.Setenv("JIDOKA_DIR", "")
	t.Setenv("JIDOKA_BASE_SHA", "")
}

func openPR(t *testing.T) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := Execute(t.Context(), []string{"pr", "open", "--title", "Use Postgres", "--body-file", "-"}, strings.NewReader("Body"), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
	return strings.TrimSpace(stdout.String())
}

// A person can open a pull request from the job's branch into another base.
func TestPROpenLeavesAPullRequestIntoAnotherBaseAlone(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	stepOnBranch(t)
	github.AddBranchPR("jidoka/j_1", "release-2", 3, "OPEN")
	if url := openPR(t); url != "https://github.com/owner/repo/pull/7" {
		t.Fatalf("pr open printed %q, want a pull request of the job's own", url)
	}
	for _, call := range github.Calls() {
		if strings.HasPrefix(call, "pr edit") {
			t.Fatalf("pr open edited a pull request that is not the job's: %q", call)
		}
	}
}

// A person can change the base of the job's pull request on the forge.
func TestPROpenKeepsTheRecordedPullRequestWhoseBaseAPersonChanged(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	stepOnBranch(t)
	github.AddBranchPR("jidoka/j_1", "release-2", 3, "OPEN")
	t.Setenv("JIDOKA_PR", "3")
	if url := openPR(t); url != "https://github.com/owner/repo/pull/3" {
		t.Fatalf("pr open printed %q, want the pull request that the job recorded", url)
	}
	for _, call := range github.Calls() {
		if strings.HasPrefix(call, "pr create") {
			t.Fatalf("pr open opened a second pull request: %q", call)
		}
	}
	if title := github.PRTitle(3); title != "Use Postgres" {
		t.Fatalf("title = %q", title)
	}

	// The number is the job's only while the head is the job's branch.
	github.AddBranchPR("feature", "main", 5, "OPEN")
	t.Setenv("JIDOKA_PR", "5")
	openPR(t)
	if title := github.PRTitle(5); title != "" {
		t.Fatalf("pr open edited the pull request of another branch: title = %q", title)
	}
}

func TestPROpenOpensThenUpdatesTheBranchsPullRequest(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	stepOnBranch(t)
	for _, title := range []string{"Use Postgres", "Use Postgres 17"} {
		var stdout, stderr bytes.Buffer
		code := Execute(t.Context(), []string{"pr", "open", "--title", title, "--body-file", "-"}, strings.NewReader("Body for "+title), &stdout, &stderr, "test")
		if code != 0 || stdout.String() != "https://github.com/owner/repo/pull/7\n" {
			t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
		}
	}
	if title, body := github.PRTitle(7), github.PRBody(7); title != "Use Postgres 17" || body != "Body for Use Postgres 17" {
		t.Fatalf("title = %q, body = %q", title, body)
	}
	creates := 0
	for _, call := range github.Calls() {
		if strings.HasPrefix(call, "pr create") {
			creates++
		}
	}
	if creates != 1 {
		t.Fatalf("calls = %q", github.Calls())
	}
}

func TestPROpenEndsTheBodyWithTheRoute(t *testing.T) {
	const route = `{"playbook":"bug-fix","reason":"The export dropped its last row.","checks":["go test ./..."]}`
	for _, test := range []struct {
		name, route, baseSHA, want string
	}{
		{name: "no route", want: "## Summary\n\nFixes the export.\n\nJob j_1\n"},
		{
			name:  "a route",
			route: route,
			want:  "## Summary\n\nFixes the export.\n\n## Route\n\nFollowed the **Bug fix** playbook: The export dropped its last row.\n\n- **Principles:** none\n- **Checks:** `go test ./...`\n\nJob j_1\n",
		},
		{name: "an eval job's route", route: route, baseSHA: strings.Repeat("d", 40), want: "## Summary\n\nFixes the export.\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			github := fakegh.Install(t, "jidoka-bot")
			stepOnBranch(t)
			control := t.TempDir()
			t.Setenv("JIDOKA_DIR", control)
			t.Setenv("JIDOKA_BASE_SHA", test.baseSHA)
			t.Setenv("JIDOKA_JOB_ID", "j_1")
			if test.route != "" {
				if err := os.WriteFile(filepath.Join(control, "route.json"), []byte(test.route), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var stdout, stderr bytes.Buffer
			if code := Execute(t.Context(), []string{"pr", "open", "--title", "Fix the export", "--body-file", "-"}, strings.NewReader("## Summary\n\nFixes the export.\n"), &stdout, &stderr, "test"); code != 0 {
				t.Fatalf("code = %d, stderr = %q", code, stderr.String())
			}
			if body := github.PRBody(7); body != test.want {
				t.Fatalf("body =\n%s\nwant\n%s", body, test.want)
			}
		})
	}
}

func TestPROpenLinksTheJobsIssue(t *testing.T) {
	route := "\n\n## Route\n\nFollowed the **Bug fix** playbook: The export dropped its last row.\n\n- **Principles:** none\n- **Checks:** none\n"
	for _, test := range []struct {
		name, issue, base, body, want string
	}{
		{name: "an issue", issue: "#12", body: "Fixes the export.\n", want: "Fixes the export.\n\nCloses #12" + route},
		{name: "a body that closes it", issue: "#12", body: "This fixes: #12\n", want: "This fixes: #12" + route},
		{name: "a base that is not the default", issue: "#12", base: "release/1.2", body: "Fixes the export.\n", want: "Fixes the export.\n\nPart of #12" + route},
		{name: "the default branch by name", issue: "#12", base: "main", body: "Fixes the export.\n", want: "Fixes the export.\n\nCloses #12" + route},
		{name: "a Linear issue", issue: "ENG-123", body: "Fixes the export.\n", want: "Fixes the export.\n\nFixes ENG-123" + route},
		{name: "no issue", body: "Fixes the export.\n", want: "Fixes the export." + route},
	} {
		t.Run(test.name, func(t *testing.T) {
			github := fakegh.Install(t, "jidoka-bot")
			root := t.TempDir()
			origin, workspace, control := filepath.Join(root, "origin.git"), filepath.Join(root, "workspace"), filepath.Join(root, "control")
			runGitCLI(t, root, "init", "--quiet", "--bare", "--initial-branch=main", origin)
			runGitCLI(t, root, "clone", "--quiet", origin, workspace)
			runGitCLI(t, workspace, "-c", "commit.gpgsign=false", "commit", "--quiet", "--allow-empty", "-m", "Start")
			runGitCLI(t, workspace, "push", "--quiet", "origin", "HEAD:main")
			runGitCLI(t, workspace, "remote", "set-head", "origin", "--auto")
			runGitCLI(t, workspace, "switch", "--quiet", "-c", "jidoka/j_1")
			stepOnBranch(t)
			t.Chdir(workspace)
			t.Setenv("JIDOKA_ISSUE", test.issue)
			t.Setenv("JIDOKA_BASE_BRANCH", test.base)
			t.Setenv("JIDOKA_DIR", control)
			if err := os.MkdirAll(control, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(control, "route.json"), []byte(`{"playbook":"bug-fix","reason":"The export dropped its last row."}`), 0o600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			if code := Execute(t.Context(), []string{"pr", "open", "--title", "Fix the export", "--body-file", "-"}, strings.NewReader(test.body), &stdout, &stderr, "test"); code != 0 {
				t.Fatalf("code = %d, stderr = %q", code, stderr.String())
			}
			if body := github.PRBody(7); body != test.want {
				t.Fatalf("body =\n%s\nwant\n%s", body, test.want)
			}
		})
	}
}

func TestPROpenShowsTheScreenshotsBeforeTheRoute(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	root := t.TempDir()
	origin, workspace, control := filepath.Join(root, "origin.git"), filepath.Join(root, "workspace"), filepath.Join(root, "control")
	runGitCLI(t, root, "init", "--quiet", "--bare", origin)
	runGitCLI(t, root, "clone", "--quiet", origin, workspace)
	runGitCLI(t, workspace, "switch", "--quiet", "-c", "jidoka/j_1")
	runGitCLI(t, workspace, "-c", "commit.gpgsign=false", "commit", "--quiet", "--allow-empty", "-m", "Show retry counts")
	stepOnBranch(t)
	t.Chdir(workspace)
	t.Setenv("JIDOKA_DIR", control)
	t.Setenv("JIDOKA_JOB_ID", "j_1")
	if err := os.MkdirAll(filepath.Join(control, "screenshots"), 0o700); err != nil {
		t.Fatal(err)
	}
	route := `{"playbook":"frontend","reason":"The board needs a retry count.","screens":[{"name":"Jobs board","light":"jobs-light.png","dark":"jobs-dark.png"}]}`
	files := map[string]string{"route.json": route, "screenshots/jobs-light.png": "\x89PNG\r\n\x1a\nlight", "screenshots/jobs-dark.png": "\x89PNG\r\n\x1a\ndark"}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(control, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var stdout, stderr bytes.Buffer
	if code := Execute(t.Context(), []string{"pr", "open", "--title", "Show retry counts", "--body-file", "-"}, strings.NewReader("Shows retry counts.\n"), &stdout, &stderr, "test"); code != 0 || stdout.String() != "https://github.com/owner/repo/pull/7\n" {
		t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
	commit := runGitCLI(t, origin, "rev-parse", "refs/jidoka/screenshots/j_1")
	raw := "https://github.com/owner/repo/raw/" + commit + "/"
	want := "Shows retry counts.\n\n## Screenshots\n\n| Screen | Before | After |\n| --- | --- | --- |\n" +
		"| Jobs board, light | New screen | ![Jobs board after, in light](" + raw + "jobs-light.png) |\n" +
		"| Jobs board, dark | New screen | ![Jobs board after, in dark](" + raw + "jobs-dark.png) |\n\n" +
		"## Route\n\nFollowed the **Frontend** playbook: The board needs a retry count.\n\n- **Principles:** none\n- **Checks:** none\n\nJob j_1\n"
	if body := github.PRBody(7); body != want {
		t.Fatalf("body =\n%s\nwant\n%s", body, want)
	}
}

func TestPROpenSaysWhatTheForgeRefused(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	github.FailOn("pr create", "pull request create failed: GraphQL: No commits between main and jidoka/j_1")
	stepOnBranch(t)
	var stdout, stderr bytes.Buffer
	code := Execute(t.Context(), []string{"pr", "open", "--title", "T", "--body-file", "-"}, strings.NewReader("B"), &stdout, &stderr, "test")
	if code == 0 || stderr.String() != "jidoka: open the pull request: pull request create failed: GraphQL: No commits between main and jidoka/j_1\n" {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
}

func TestPROpenOnForgejo(t *testing.T) {
	server := fakeforgejo.New(t, "step-token", fakeforgejo.User{Login: "jidoka"})
	app := server.AddRepo("owner", "app")
	stepOnBranch(t)
	t.Setenv("JIDOKA_REPO", "forgejo.test/owner/app")
	t.Setenv("JIDOKA_FORGE_KIND", "forgejo")
	t.Setenv("JIDOKA_FORGE_API_URL", server.APIURL())
	for _, title := range []string{"Use Postgres", "Use Postgres 17"} {
		var stdout, stderr bytes.Buffer
		code := Execute(t.Context(), []string{"pr", "open", "--title", title, "--body-file", "-"}, strings.NewReader("Body for "+title), &stdout, &stderr, "test")
		if code != 0 || stdout.String() != "https://forgejo.test/owner/app/pulls/1\n" {
			t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
		}
	}
	server.Read(func() {
		if len(app.Pulls) != 1 || app.Pulls[0].Title != "Use Postgres 17" || app.Pulls[0].Body != "Body for Use Postgres 17" || app.Pulls[0].Head != "jidoka/j_1" {
			t.Fatalf("pulls = %+v", app.Pulls)
		}
	})
}

func TestStepCommandsNeedAForgeTheyCanReach(t *testing.T) {
	fakegh.Install(t, "jidoka-bot")
	for _, test := range []struct {
		name, variable, value, want string
	}{
		{"no repository", "JIDOKA_REPO", "", "runs inside a step"},
		{"no token", "JIDOKA_FORGE_TOKEN", "", "needs the step's forge token"},
		{"unknown kind", "JIDOKA_FORGE_KIND", "gitlab", `of kind "gitlab"`},
		{"Forgejo without its API", "JIDOKA_FORGE_KIND", "forgejo", "needs the forge's API root in JIDOKA_FORGE_API_URL"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stepOnBranch(t)
			t.Setenv(test.variable, test.value)
			for _, args := range [][]string{{"checkout"}, {"pr", "open", "--title", "T", "--body-file", "-"}} {
				var stdout, stderr bytes.Buffer
				if code := Execute(t.Context(), args, strings.NewReader(""), &stdout, &stderr, "test"); code == 0 || !strings.Contains(stderr.String(), test.want) {
					t.Fatalf("%v: code = %d, stderr = %q", args, code, stderr.String())
				}
			}
		})
	}
}

func TestPROpenNamesAndAssignsWhoStartedTheJob(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	stepOnBranch(t)
	t.Setenv("JIDOKA_JOB_ID", "j_1")
	t.Setenv("JIDOKA_STARTED_BY", "ana")
	t.Setenv("JIDOKA_STARTED_BY_EMAIL", "5+ana@users.noreply.github.com")
	t.Setenv("JIDOKA_STARTED_FROM", "from the web app")
	t.Setenv("JIDOKA_JOB_URL", "https://jidoka.example.com/#/jobs/j_1")
	var stdout, stderr bytes.Buffer
	if code := Execute(t.Context(), []string{"pr", "open", "--title", "T", "--body-file", "-"}, strings.NewReader("Body"), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
	if body, want := github.PRBody(7), "Body\n\nStarted by @ana from the web app · Job [j_1](https://jidoka.example.com/#/jobs/j_1)\n"; body != want {
		t.Fatalf("body = %q, want %q", body, want)
	}
	if got := github.Assignees(7); len(got) != 1 || got[0] != "ana" {
		t.Fatalf("assignees = %q, want ana", got)
	}
}
