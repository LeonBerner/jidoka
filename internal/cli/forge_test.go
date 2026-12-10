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
