package runner

import (
	"encoding/base64"
	"encoding/pem"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

const fetchTestToken = "forge-token-fetch-0123456789abcdef"

// privateGitServer serves bare over HTTPS as owner/repo, like a private
// repository: every request needs basic auth x-access-token:<token>. It
// returns the repository as a run request names it and a CA file for git.
func privateGitServer(t *testing.T, bare, token string) (repository, caFile string) {
	t.Helper()
	execPath, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	backend := filepath.Join(strings.TrimSpace(string(execPath)), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skipf("git-http-backend is not installed: %v", err)
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "owner"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(bare, filepath.Join(root, "owner", "repo.git")); err != nil {
		t.Fatal(err)
	}
	// The pinned base is on no branch after a force-push, as GitHub still
	// serves it by its SHA.
	runTestGit(t, bare, "config", "uploadpack.allowAnySHA1InWant", "true")
	git := &cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "HOME=" + t.TempDir()}}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, password, ok := r.BasicAuth(); !ok || user != "x-access-token" || password != token {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		git.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	caFile = filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	return strings.TrimPrefix(server.URL, "https://") + "/owner/repo", caFile
}

// pausedAtGateThenForcePushed pauses a run at a gate over a checkout of a
// private HTTPS repository, then force-pushes its base branch so the
// checkpoint's pinned base is on no branch. It returns the resume request,
// whose checkout is shallow and does not hold the base.
func pausedAtGateThenForcePushed(t *testing.T, bare, repository, caFile, marker string) (runnerv1.RunRequest, string) {
	t.Helper()
	probe := t.TempDir()
	runTestGit(t, probe, "clone", "--quiet", bare, ".")
	initialBaseSHA := runTestGit(t, probe, "rev-parse", "HEAD")

	// The checkout clones from disk and points origin at the HTTPS server,
	// so only the runner's own fetch needs the token.
	checkout := `git clone --quiet --depth=1 'file://` + bare + `' . && git remote set-url origin "https://$JIDOKA_FORGE_HOST/owner/repo.git" && (git switch "$JIDOKA_BRANCH" 2>/dev/null || git switch -c "$JIDOKA_BRANCH")`
	request := func(steps ...runnerv1.Step) runnerv1.RunRequest {
		request := stepsRequest(steps...)
		request.Repository = repository
		request.ForgeKind = "forgejo"
		return request
	}
	res1, _ := runWithForge(t, request(
		runnerv1.Step{Name: "checkout", Run: checkout},
		runnerv1.Step{Name: "spec", Run: `
printf 'agent spec version\n' > README.md
git add README.md
git commit -m "Agent modifies README"
printf 'Spec details\n' > "$JIDOKA_DIR/spec.md"
`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "spec.md"}},
		runnerv1.Step{Name: "implement", Run: `true`},
	), fetchTestToken, caFile)
	if res1.State != StateWaiting || res1.Checkpoint == nil || res1.Checkpoint.BaseSHA != initialBaseSHA {
		t.Fatalf("res1 = %+v, want a checkpoint pinned to %s", res1, initialBaseSHA)
	}

	// While the gate waits, main is rewritten, so no branch holds the base.
	rewriter := t.TempDir()
	runTestGit(t, rewriter, "clone", "--quiet", bare, ".")
	runTestGit(t, rewriter, "switch", "--quiet", "--orphan", "rewritten")
	if err := os.WriteFile(filepath.Join(rewriter, "README.md"), []byte("rewritten history\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, rewriter, "add", "README.md")
	runTestGit(t, rewriter, "commit", "--quiet", "-m", "Rewritten main")
	runTestGit(t, rewriter, "push", "--quiet", "--force", "origin", "rewritten:main")

	// A step may name helpers of its own for the forge's host. The runner's
	// git must still start none of them.
	plant := ` && git config credential.helper '!touch ` + marker + `' && git config "credential.https://$JIDOKA_FORGE_HOST.helper" '!touch ` + marker + `' && git config "credential.https://$JIDOKA_FORGE_HOST/owner/repo.git.helper" '!touch ` + marker + `'`
	resume := request(
		runnerv1.Step{Name: "checkout", Run: checkout + plant},
		runnerv1.Step{Name: "spec", Run: `exit 99`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "spec.md"}},
		runnerv1.Step{Name: "implement", Run: `
test "$(git rev-parse HEAD~1)" = "` + initialBaseSHA + `"
grep -q "agent spec version" README.md
printf 'Restored the force-pushed base.\n' > "$JIDOKA_DIR/result.md"
`},
	)
	resume.ResumeFromStep = "implement"
	resume.Checkpoint = res1.Checkpoint
	return resume, initialBaseSHA
}

func runWithForge(t *testing.T, request runnerv1.RunRequest, token, caFile string) (RunResult, string) {
	t.Helper()
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{
		Request: request, Root: root, GitHubToken: token, Home: filepath.Join(root, "home"),
		Environment: []string{"PATH=" + os.Getenv("PATH"), "GIT_SSL_CAINFO=" + caFile},
	})
	if err != nil {
		t.Fatal(err)
	}
	dataDirectory := t.TempDir()
	return RunSteps(t.Context(), request, workspace, dataDirectory), filepath.Join(dataDirectory, "runs", request.RunID, "events.jsonl")
}

// runText is everything a run shows: its result and its event log, with each
// step's output decoded.
func runText(t *testing.T, result RunResult, events string) string {
	t.Helper()
	var text strings.Builder
	text.WriteString(result.Error)
	if result.Report != nil {
		text.WriteString(result.Report.Summary)
	}
	for _, stage := range result.Stages {
		text.WriteString(stage.Error)
	}
	for _, event := range readEvents(t, events) {
		text.WriteString(event.Message)
		if data, err := base64.StdEncoding.DecodeString(event.Data); err == nil {
			text.Write(data)
		}
	}
	return text.String()
}

func TestAResumeFetchesTheBaseFromAPrivateRepositoryWithTheForgeToken(t *testing.T) {
	bare := initBareRemote(t)
	repository, caFile := privateGitServer(t, bare, fetchTestToken)
	marker := filepath.Join(t.TempDir(), "marker")
	resume, _ := pausedAtGateThenForcePushed(t, bare, repository, caFile, marker)

	res2, events := runWithForge(t, resume, fetchTestToken, caFile)
	if res2.State != StateSucceeded || res2.Report == nil || res2.Report.Summary != "Restored the force-pushed base." {
		t.Fatalf("res2 = %+v", res2)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("the runner's git started a credential helper the step named (marker: %v)", err)
	}
	if text := runText(t, res2, events); strings.Contains(text, fetchTestToken) {
		t.Fatalf("the run shows the token: %q", text)
	}
}

func TestAResumeWithAWrongTokenSaysWhichBaseItCouldNotFetchAndHidesTheToken(t *testing.T) {
	bare := initBareRemote(t)
	repository, caFile := privateGitServer(t, bare, fetchTestToken)
	marker := filepath.Join(t.TempDir(), "marker")
	resume, baseSHA := pausedAtGateThenForcePushed(t, bare, repository, caFile, marker)

	const wrongToken = "wrong-token-0123456789abcdef"
	res2, events := runWithForge(t, resume, wrongToken, caFile)
	if res2.State != StateFailed || res2.FailedStep != "implement" {
		t.Fatalf("res2 = %+v", res2)
	}
	if want := "restore checkpoint: resolve checkpoint base commit " + baseSHA + ": fetch base commit " + baseSHA + " from origin: "; !strings.HasPrefix(res2.Error, want) {
		t.Fatalf("res2.Error = %q, want it to start with %q", res2.Error, want)
	}
	if !strings.Contains(res2.Error, "Authentication failed") {
		t.Fatalf("res2.Error = %q, want git's reason", res2.Error)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("the runner's git started a credential helper the step named (marker: %v)", err)
	}
	text := runText(t, res2, events)
	for _, token := range []string{wrongToken, fetchTestToken} {
		if strings.Contains(text, token) {
			t.Fatalf("the run shows a token: %q", text)
		}
	}
}
