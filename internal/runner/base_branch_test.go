package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func TestStepEnvironmentBaseBranchVars(t *testing.T) {
	t.Run("default base branch", func(t *testing.T) {
		req := stepsRequest(runnerv1.Step{
			Name: "env",
			Run:  `printf '%s|%s' "$JIDOKA_BASE_BRANCH" "$JIDOKA_BASE_REF" > out`,
		})
		res, ws := run(t, req)
		if res.State != StateSucceeded {
			t.Fatalf("result = %+v", res)
		}
		got, err := os.ReadFile(filepath.Join(ws.Directory, "out"))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "|origin/HEAD" {
			t.Fatalf("env output = %q, want |origin/HEAD", got)
		}
	})

	t.Run("custom base branch", func(t *testing.T) {
		req := stepsRequest(runnerv1.Step{
			Name: "env",
			Run:  `printf '%s|%s' "$JIDOKA_BASE_BRANCH" "$JIDOKA_BASE_REF" > out`,
		})
		req.BaseBranch = "release/1.2"
		res, ws := run(t, req)
		if res.State != StateSucceeded {
			t.Fatalf("result = %+v", res)
		}
		got, err := os.ReadFile(filepath.Join(ws.Directory, "out"))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "release/1.2|origin/release/1.2" {
			t.Fatalf("env output = %q, want release/1.2|origin/release/1.2", got)
		}
	})

	t.Run("invalid base branch rejected", func(t *testing.T) {
		req := stepsRequest(runnerv1.Step{Name: "env", Run: "true"})
		req.BaseBranch = "-bad"
		root := t.TempDir()
		if _, err := PrepareWorkspace(WorkspaceOptions{
			Request:     req,
			Root:        root,
			GitHubToken: "tok",
			Home:        filepath.Join(root, "home"),
		}); err == nil {
			t.Fatal("expected PrepareWorkspace to reject invalid BaseBranch")
		}
	})
}

// A step gets the job's issue as JIDOKA_ISSUE, empty when the job has none.
func TestStepEnvironmentIssue(t *testing.T) {
	for _, issue := range []string{"", "#12"} {
		req := stepsRequest(runnerv1.Step{Name: "env", Run: `printf '%s|%s' "${JIDOKA_ISSUE-unset}" "$JIDOKA_BASE_BRANCH" > out`})
		req.Issue = issue
		res, ws := run(t, req)
		if res.State != StateSucceeded {
			t.Fatalf("result = %+v", res)
		}
		got, err := os.ReadFile(filepath.Join(ws.Directory, "out"))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != issue+"|" {
			t.Fatalf("env output = %q, want %q", got, issue+"|")
		}
	}
}

func TestCheckpointUsesCustomBaseBranch(t *testing.T) {
	bare := initBareRemote(t)
	// Add a release/1.2 branch on bare with its own commit beyond main.
	seed := t.TempDir()
	runTestGit(t, seed, "clone", "--quiet", bare, ".")
	runTestGit(t, seed, "switch", "-c", "release/1.2")
	if err := os.WriteFile(filepath.Join(seed, "release-only.txt"), []byte("on release\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, seed, "add", "release-only.txt")
	runTestGit(t, seed, "commit", "-m", "Release branch commit")
	runTestGit(t, seed, "push", "-u", "origin", "release/1.2")

	checkout := `git clone --quiet '` + bare + `' . && git fetch --quiet origin "+refs/heads/$JIDOKA_BASE_BRANCH:refs/remotes/origin/$JIDOKA_BASE_BRANCH" && git switch --no-track -c "$JIDOKA_BRANCH" "$JIDOKA_BASE_REF"`
	req1 := stepsRequest(
		runnerv1.Step{Name: "checkout", Run: checkout},
		runnerv1.Step{Name: "implement", Run: `
echo "job change" > job.txt
git add job.txt
git commit -m "Job commit"
`},
		runnerv1.Step{Name: "review", Run: "exit 1"},
	)
	req1.BaseBranch = "release/1.2"
	res1, _ := run(t, req1)
	if res1.State != StateFailed || res1.Checkpoint == nil {
		t.Fatalf("res1 = %+v, want failed with checkpoint", res1)
	}
	if res1.Checkpoint.BaseRef != "origin/release/1.2" {
		t.Fatalf("Checkpoint.BaseRef = %q, want origin/release/1.2", res1.Checkpoint.BaseRef)
	}
	if strings.Contains(string(res1.Checkpoint.Patch), "Release branch commit") {
		t.Fatalf("checkpoint patch must not include commits already on release/1.2:\n%s", res1.Checkpoint.Patch)
	}
	if !strings.Contains(string(res1.Checkpoint.Patch), "Job commit") {
		t.Fatalf("checkpoint patch missing Job commit:\n%s", res1.Checkpoint.Patch)
	}

	// Resume from review in a fresh workspace and verify 1 commit ahead of origin/release/1.2.
	req2 := stepsRequest(
		runnerv1.Step{Name: "checkout", Run: checkout},
		runnerv1.Step{Name: "implement", Run: "exit 99"},
		runnerv1.Step{Name: "review", Run: `
test "$(git rev-list --count "$JIDOKA_BASE_REF..HEAD")" = "1"
test -f release-only.txt
test -f job.txt
`},
	)
	req2.BaseBranch = "release/1.2"
	req2.ResumeFromStep = "review"
	req2.Checkpoint = res1.Checkpoint
	res2, _ := run(t, req2)
	if res2.State != StateSucceeded {
		t.Fatalf("res2 = %+v", res2)
	}
}
