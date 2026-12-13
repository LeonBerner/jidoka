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

// stepOnBranch is a step's environment in a repository on jidoka/j_1, with
// the forge variables a GitHub run gets and no control directory.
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
	t.Setenv("JIDOKA_DIR", "")
	t.Setenv("JIDOKA_ISSUE", "")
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

// The body jidoka pr open gives the forge ends with the route the agent wrote
// in $JIDOKA_DIR/route.json, and is the body as given when it wrote none.
func TestPROpenEndsTheBodyWithTheRoute(t *testing.T) {
	for _, test := range []struct {
		name, route, want string
	}{
		{name: "no route", want: "## Summary\n\nFixes the export.\n"},
		{
			name:  "a route",
			route: `{"playbook":"bug-fix","reason":"The export dropped its last row.","checks":["go test ./..."]}`,
			want:  "## Summary\n\nFixes the export.\n\n## Route\n\nFollowed the **Bug fix** playbook: The export dropped its last row.\n\n- **Principles:** none\n- **Checks:** `go test ./...`\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			github := fakegh.Install(t, "jidoka-bot")
			stepOnBranch(t)
			control := t.TempDir()
			t.Setenv("JIDOKA_DIR", control)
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

// When route.json lists screens, jidoka pr open pushes their screenshots to
// the job's screenshots branch and shows them before the route, from that
// branch on GitHub. It still prints only the pull request's URL.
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
	want := "Shows retry counts.\n\n## Screenshots\n\n| Screen | Light | Dark |\n| --- | --- | --- |\n" +
		"| Jobs board | ![Jobs board in light](" + raw + "jobs-light.png) | ![Jobs board in dark](" + raw + "jobs-dark.png) |\n\n" +
		"## Route\n\nFollowed the **Frontend** playbook: The board needs a retry count.\n\n- **Principles:** none\n- **Checks:** none\n"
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

// On a Forgejo repository, jidoka pr open reaches the Forgejo API that
// JIDOKA_FORGE_API_URL names, with the step's token.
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

// When the job works on an issue, jidoka pr open links the pull request to it with a line
// the forge or Linear reads, before the route, unless the body already closes it. Only a
// merge into the default branch closes an issue, so a pull request into another branch only
// names it.
func TestPROpenLinksThePullRequestToItsIssue(t *testing.T) {
	const route = `{"playbook":"bug-fix","reason":"The export dropped its last row.","checks":["go test ./..."]}`
	const routeSection = "## Route\n\nFollowed the **Bug fix** playbook: The export dropped its last row.\n\n- **Principles:** none\n- **Checks:** `go test ./...`\n"
	for _, test := range []struct {
		name, issue, base, body, want string
	}{
		{name: "an issue", issue: "#12", body: "Fixes the export.\n", want: "Fixes the export.\n\nCloses #12\n\n" + routeSection},
		{name: "a body that closes it", issue: "#12", body: "Fixes the export.\n\nfixes: #12\n", want: "Fixes the export.\n\nfixes: #12\n\n" + routeSection},
		{name: "another branch", issue: "#12", base: "release/1.2", body: "Fixes the export.\n", want: "Fixes the export.\n\nPart of #12\n\n" + routeSection},
		{name: "the default branch by name", issue: "#12", base: "main", body: "Fixes the export.\n", want: "Fixes the export.\n\nCloses #12\n\n" + routeSection},
		{name: "a Linear issue", issue: "ENG-123", base: "release/1.2", body: "Fixes the export.\n", want: "Fixes the export.\n\nFixes ENG-123\n\n" + routeSection},
		{name: "no issue", body: "Fixes the export.\n", want: "Fixes the export.\n\n" + routeSection},
	} {
		t.Run(test.name, func(t *testing.T) {
			github := fakegh.Install(t, "jidoka-bot")
			stepOnBranch(t)
			control := t.TempDir()
			t.Setenv("JIDOKA_DIR", control)
			t.Setenv("JIDOKA_ISSUE", test.issue)
			t.Setenv("JIDOKA_BASE_BRANCH", test.base)
			if err := os.WriteFile(filepath.Join(control, "route.json"), []byte(route), 0o600); err != nil {
				t.Fatal(err)
			}
			// The second pr open updates the pull request the first opened, and keeps the line.
			for range 2 {
				var stdout, stderr bytes.Buffer
				if code := Execute(t.Context(), []string{"pr", "open", "--title", "Fix the export", "--body-file", "-"}, strings.NewReader(test.body), &stdout, &stderr, "test"); code != 0 {
					t.Fatalf("code = %d, stderr = %q", code, stderr.String())
				}
				if body := github.PRBody(7); body != test.want {
					t.Fatalf("body =\n%s\nwant\n%s", body, test.want)
				}
			}
		})
	}
}

// When the forge cannot say which branch is the default, a pull request into another branch
// names its issue without closing it, and the step says why.
func TestPROpenNamesTheIssueWhenTheDefaultBranchIsUnknown(t *testing.T) {
	server := fakeforgejo.New(t, "step-token", fakeforgejo.User{Login: "jidoka"})
	app := server.AddRepo("owner", "app")
	stepOnBranch(t)
	t.Setenv("JIDOKA_REPO", "forgejo.test/owner/app")
	t.Setenv("JIDOKA_FORGE_KIND", "forgejo")
	t.Setenv("JIDOKA_FORGE_API_URL", server.APIURL())
	t.Setenv("JIDOKA_ISSUE", "#3")
	t.Setenv("JIDOKA_BASE_BRANCH", "main")
	server.Update(func() { app.DefaultBranch = "" })
	var stdout, stderr bytes.Buffer
	if code := Execute(t.Context(), []string{"pr", "open", "--title", "T", "--body-file", "-"}, strings.NewReader("B"), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
	server.Read(func() {
		if len(app.Pulls) != 1 || app.Pulls[0].Body != "B\n\nPart of #3\n" {
			t.Fatalf("pulls = %+v", app.Pulls)
		}
	})
	if !strings.Contains(stderr.String(), "read the default branch of forgejo.test/owner/app") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}
