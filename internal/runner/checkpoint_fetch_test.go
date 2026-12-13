package runner

import (
	"encoding/pem"
	"io/fs"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
)

// privateGitServer is a git server over https that, like a private
// repository on a forge, serves owner/remote.git only to basic auth
// x-access-token:<token>. It serves a commit asked for by its SHA even when
// no branch points at it, as GitHub does.
type privateGitServer struct {
	bare string // the served repository, to push to directly
	host string
	url  string
	ca   string // the server's certificate, for GIT_SSL_CAINFO
}

func newPrivateGitServer(t *testing.T, token string) privateGitServer {
	t.Helper()
	execPath, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	backend := filepath.Join(strings.TrimSpace(string(execPath)), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skipf("git-http-backend: %v", err)
	}
	root := t.TempDir()
	bare := filepath.Join(root, "owner", "remote.git")
	if err := os.MkdirAll(filepath.Dir(bare), 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, root, "clone", "--quiet", "--bare", initBareRemote(t), bare)
	runTestGit(t, bare, "config", "uploadpack.allowAnySHA1InWant", "true")
	gitBackend := &cgi.Handler{
		Path: backend,
		Env:  []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1"},
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, password, ok := r.BasicAuth(); !ok || user != "x-access-token" || password != token {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		gitBackend.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	host := strings.TrimPrefix(server.URL, "https://")
	return privateGitServer{bare: bare, host: host, url: server.URL + "/owner/remote.git", ca: ca}
}

// request is a run of steps on the server's repository.
func (s privateGitServer) request(steps ...runnerv1.Step) runnerv1.RunRequest {
	request := stepsRequest(steps...)
	request.Repository = s.host + "/owner/remote"
	request.Vars = map[string]string{"repo": request.Repository}
	request.ForgeKind = forge.KindForgejo
	request.ForgeAPIURL = "https://" + s.host + "/api/v1"
	return request
}

// run runs request with token as the job's forge token, and returns the
// result and every file the run wrote outside its workspace.
func (s privateGitServer) run(t *testing.T, request runnerv1.RunRequest, token string) (RunResult, string) {
	t.Helper()
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{
		Request:     request,
		Root:        root,
		GitHubToken: token,
		Environment: []string{"PATH=" + os.Getenv("PATH"), "GIT_SSL_CAINFO=" + s.ca},
		Home:        filepath.Join(root, "home"),
	})
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	return RunSteps(t.Context(), request, workspace, data), data
}

// pauseAtGate runs a job that commits a change and waits at a gate, then
// force-pushes main, so the checkpoint's pinned base is on no branch.
func (s privateGitServer) pauseAtGate(t *testing.T, token string) *runnerv1.Checkpoint {
	t.Helper()
	initialBase := runTestGit(t, s.bare, "rev-parse", "main")
	first, _ := s.run(t, s.request(
		runnerv1.Step{Name: "checkout", Run: `git clone --quiet '` + s.url + `' . && git switch -c "$JIDOKA_BRANCH"`},
		runnerv1.Step{Name: "spec", Run: `printf 'agent spec\n' > README.md && git add README.md && git commit --quiet -m spec && printf 'Spec\n' > "$JIDOKA_DIR/spec.md"`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "spec.md"}},
		runnerv1.Step{Name: "implement", Run: `true`},
	), token)
	if first.State != StateWaiting || first.Checkpoint == nil || first.Checkpoint.BaseSHA != initialBase {
		t.Fatalf("first = %+v", first)
	}

	rewrite := t.TempDir()
	runTestGit(t, rewrite, "clone", "--quiet", s.bare, ".")
	if err := os.WriteFile(filepath.Join(rewrite, "README.md"), []byte("rewritten\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, rewrite, "commit", "--quiet", "--amend", "-am", "Rewritten history")
	runTestGit(t, rewrite, "push", "--quiet", "--force", "origin", "main")
	if branches := runTestGit(t, s.bare, "branch", "--contains", initialBase); branches != "" {
		t.Fatalf("the pinned base is still on %q", branches)
	}
	return first.Checkpoint
}

func TestAResumeFetchesAPinnedBaseOnNoBranchFromAPrivateRepository(t *testing.T) {
	const token = "forge-token-for-the-job"
	server := newPrivateGitServer(t, token)
	checkpoint := server.pauseAtGate(t, token)

	// The step names helpers of its own in .git/config. The runner's git
	// must start neither, and still fetch with the forge's.
	marker := filepath.Join(t.TempDir(), "helper-ran")
	checkout := `git clone --quiet --depth=1 '` + server.url + `' . && git switch -c "$JIDOKA_BRANCH" &&
git config credential.helper '!touch ` + marker + `; false' &&
git config 'credential.https://` + server.host + `.helper' '!touch ` + marker + `; false'`
	request := server.request(
		runnerv1.Step{Name: "checkout", Run: checkout},
		runnerv1.Step{Name: "spec", Run: `exit 99`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "spec.md"}},
		runnerv1.Step{Name: "implement", Run: `
test "$(git rev-parse HEAD~1)" = "` + checkpoint.BaseSHA + `"
grep -q "agent spec" README.md
printf 'Resumed on the pinned base.\n' > "$JIDOKA_DIR/result.md"
`},
	)
	request.ResumeFromStep = "implement"
	request.Checkpoint = checkpoint

	result, _ := server.run(t, request, token)
	if result.State != StateSucceeded || result.Report == nil || result.Report.Summary != "Resumed on the pinned base." {
		t.Fatalf("result = %+v", result)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the runner's git ran a credential helper from the workspace's .git/config")
	}
}

func TestAResumeWithAWrongTokenSaysWhichBaseItCouldNotFetchAndHidesTheToken(t *testing.T) {
	const token, wrong = "forge-token-for-the-job", "a-wrong-forge-token"
	server := newPrivateGitServer(t, token)
	checkpoint := server.pauseAtGate(t, token)

	// The step clones without the server, so only the runner's own fetch
	// meets the wrong token.
	request := server.request(
		runnerv1.Step{Name: "checkout", Run: `git clone --quiet --depth=1 'file://` + server.bare + `' . && git remote set-url origin '` + server.url + `' && git switch -c "$JIDOKA_BRANCH"`},
		runnerv1.Step{Name: "spec", Run: `exit 99`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "spec.md"}},
		runnerv1.Step{Name: "implement", Run: `true`},
	)
	request.ResumeFromStep = "implement"
	request.Checkpoint = checkpoint

	result, data := server.run(t, request, wrong)
	if result.State != StateFailed || result.FailedStep != "implement" ||
		!strings.Contains(result.Error, "fetch base commit "+checkpoint.BaseSHA) {
		t.Fatalf("result = %+v", result)
	}
	if strings.Contains(result.Error, wrong) || (result.Report != nil && strings.Contains(result.Report.Summary, wrong)) {
		t.Fatalf("the result shows the token: %+v", result)
	}
	err := filepath.WalkDir(data, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		body, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(body), wrong) {
			t.Errorf("%s shows the token", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
