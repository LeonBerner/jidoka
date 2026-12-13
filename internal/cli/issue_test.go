package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/fakegh"
)

// The body jidoka pr open gives the forge names the job's issue in
// $JIDOKA_ISSUE with a closing line before the route, unless it closes the
// issue already, and links it without closing it into another base branch.
func TestPROpenLinksThePullRequestToItsIssue(t *testing.T) {
	route := "\n\n## Route\n\nFollowed the **Bug fix** playbook: The export dropped its last row.\n\n- **Principles:** none\n- **Checks:** none\n"
	for _, test := range []struct {
		name, issue, base, body, want string
	}{
		{name: "no issue", body: "Fixes the export.", want: "Fixes the export." + route},
		{name: "an issue", issue: "#12", body: "Fixes the export.", want: "Fixes the export.\n\nCloses #12" + route},
		{name: "a Linear issue", issue: "ENG-123", body: "Fixes the export.", want: "Fixes the export.\n\nFixes ENG-123" + route},
		{name: "a body that closes it already", issue: "#12", body: "Fixes the export.\n\nfixes: #12\n", want: "Fixes the export.\n\nfixes: #12" + route},
		{name: "another base branch", issue: "#12", base: "release/1.2", body: "Fixes the export.", want: "Fixes the export.\n\nPart of #12" + route},
	} {
		t.Run(test.name, func(t *testing.T) {
			github := fakegh.Install(t, "jidoka-bot")
			stepOnBranch(t)
			control := t.TempDir()
			t.Setenv("JIDOKA_DIR", control)
			t.Setenv("JIDOKA_ISSUE", test.issue)
			t.Setenv("JIDOKA_BASE_BRANCH", test.base)
			if err := os.WriteFile(filepath.Join(control, "route.json"), []byte(`{"playbook":"bug-fix","reason":"The export dropped its last row."}`), 0o600); err != nil {
				t.Fatal(err)
			}
			// Running it again on the open pull request keeps the one line.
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

// A base branch that is the repository's default branch, as the clone knows
// it, gets the closing line.
func TestPROpenClosesTheIssueIntoTheDefaultBranchByName(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	root := t.TempDir()
	origin, seed, workspace := filepath.Join(root, "origin.git"), filepath.Join(root, "seed"), filepath.Join(root, "workspace")
	runGitCLI(t, root, "init", "--quiet", "--bare", "--initial-branch=trunk", origin)
	runGitCLI(t, root, "clone", "--quiet", origin, seed)
	runGitCLI(t, seed, "switch", "--quiet", "-c", "trunk")
	runGitCLI(t, seed, "-c", "commit.gpgsign=false", "commit", "--quiet", "--allow-empty", "-m", "Start")
	runGitCLI(t, seed, "push", "--quiet", "origin", "trunk")
	runGitCLI(t, root, "clone", "--quiet", origin, workspace)
	runGitCLI(t, workspace, "switch", "--quiet", "-c", "jidoka/j_1")
	stepOnBranch(t)
	t.Chdir(workspace)
	t.Setenv("JIDOKA_ISSUE", "#12")
	t.Setenv("JIDOKA_BASE_BRANCH", "trunk")
	var stdout, stderr bytes.Buffer
	if code := Execute(t.Context(), []string{"pr", "open", "--title", "Fix the export", "--body-file", "-"}, strings.NewReader("Fixes the export."), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
	if body, want := github.PRBody(7), "Fixes the export.\n\nCloses #12\n"; body != want {
		t.Fatalf("body = %q, want %q", body, want)
	}
}
