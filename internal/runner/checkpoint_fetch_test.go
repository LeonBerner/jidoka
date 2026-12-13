package runner

import (
	"encoding/base64"
	"encoding/pem"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
)

const fetchToken = "forge-token-fetch-0123456789abcdef"

// privateRemote is a repository served over HTTPS by git http-backend, which
// answers only a request with the forge token's basic auth, as a private
// repository on a forge does.
type privateRemote struct {
	bare string // the repository on disk, for the test's own git
	repo string // host/owner/name, the job's repository
	url  string
	ca   string // the server's certificate, for GIT_SSL_CAINFO
}

func servePrivateRemote(t *testing.T) privateRemote {
	t.Helper()
	backend := filepath.Join(strings.TrimSpace(runTestGit(t, t.TempDir(), "--exec-path")), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skipf("git http-backend is not installed: %v", err)
	}
	root := t.TempDir()
	bare := filepath.Join(root, "owner", "repo.git")
	runTestGit(t, t.TempDir(), "clone", "--quiet", "--bare", initBareRemote(t), bare)
	// GitHub serves a commit by its SHA after no branch points at it.
	runTestGit(t, bare, "config", "uploadpack.allowAnySHA1InWant", "true")
	cgiHandler := &cgi.Handler{Path: backend, Root: "/", Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, password, ok := r.BasicAuth(); !ok || user != "x-access-token" || password != fetchToken {
			w.Header().Set("WWW-Authenticate", `Basic realm="private"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		cgiHandler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	host := strings.TrimPrefix(server.URL, "https://")
	if _, err := forge.ParseRepo(host + "/owner/repo"); err != nil {
		t.Fatal(err)
	}
	return privateRemote{bare: bare, repo: host + "/owner/repo", url: server.URL + "/owner/repo.git", ca: ca}
}

func (p privateRemote) request(steps ...runnerv1.Step) runnerv1.RunRequest {
	request := stepsRequest(steps...)
	request.Repository = p.repo
	request.ForgeKind = forge.KindForgejo
	request.Vars = map[string]string{"repo": p.repo}
	return request
}

func (p privateRemote) run(t *testing.T, request runnerv1.RunRequest, token string) (RunResult, string) {
	t.Helper()
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{
		Request: request, Root: root, GitHubToken: token, Home: filepath.Join(root, "home"),
		Environment: []string{"PATH=" + os.Getenv("PATH"), "GIT_SSL_CAINFO=" + p.ca},
	})
	if err != nil {
		t.Fatal(err)
	}
	dataDirectory := t.TempDir()
	result := RunSteps(t.Context(), request, workspace, dataDirectory)
	var output strings.Builder
	for _, event := range readEvents(t, filepath.Join(dataDirectory, "runs", request.RunID, "events.jsonl")) {
		if event.Type == "process.output" {
			data, err := base64.StdEncoding.DecodeString(event.Data)
			if err != nil {
				t.Fatal(err)
			}
			output.Write(data)
		}
	}
	return result, output.String()
}

// pauseAtGateThenForcePush runs to a gate with a commit on the job's branch,
// then force-pushes the base branch, so the checkpoint's base is on no
// branch of the remote.
func (p privateRemote) pauseAtGateThenForcePush(t *testing.T) (*runnerv1.Checkpoint, string) {
	t.Helper()
	initialBaseSHA := runTestGit(t, p.bare, "rev-parse", "main")
	paused, _ := p.run(t, p.request(
		runnerv1.Step{Name: "checkout", Run: `git clone --quiet '` + p.url + `' . && git switch -c "$JIDOKA_BRANCH"`},
		runnerv1.Step{Name: "spec", Run: `printf 'agent spec version\n' > README.md && git commit -qam "Agent modifies README"`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?"}},
		runnerv1.Step{Name: "implement", Run: `true`},
	), fetchToken)
	if paused.State != StateWaiting || paused.Checkpoint == nil || paused.Checkpoint.BaseSHA != initialBaseSHA {
		t.Fatalf("paused = %+v, want a checkpoint based on %s", paused, initialBaseSHA)
	}
	rewriter := t.TempDir()
	runTestGit(t, rewriter, "clone", "--quiet", p.bare, ".")
	runTestGit(t, rewriter, "switch", "--quiet", "--orphan", "rewritten")
	if err := os.WriteFile(filepath.Join(rewriter, "README.md"), []byte("rewritten history\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, rewriter, "add", "README.md")
	runTestGit(t, rewriter, "commit", "--quiet", "-m", "Rewritten history")
	runTestGit(t, rewriter, "push", "--quiet", "--force", "origin", "rewritten:main")
	if branches := runTestGit(t, p.bare, "branch", "--contains", initialBaseSHA); branches != "" {
		t.Fatalf("the pinned base is still on %q", branches)
	}
	return paused.Checkpoint, initialBaseSHA
}

// A resume whose shallow checkout lacks the checkpoint's base fetches it from
// a private repository with the job's token. A credential helper a step
// wrote into .git/config is never started by the runner's git.
func TestAResumeFetchesTheCheckpointBaseFromAPrivateRemote(t *testing.T) {
	remote := servePrivateRemote(t)
	checkpoint, initialBaseSHA := remote.pauseAtGateThenForcePush(t)
	host := strings.TrimSuffix(remote.repo, "/owner/repo")
	marker := filepath.Join(t.TempDir(), "helper-ran")
	plant := `!f() { touch '` + marker + `'; }; f`
	request := remote.request(
		runnerv1.Step{Name: "checkout", Run: `git clone --quiet --depth=1 '` + remote.url + `' . && git switch -c "$JIDOKA_BRANCH" &&
git config credential.helper '` + plant + `' &&
git config 'credential.https://` + host + `.helper' '` + plant + `' &&
git config 'credential.https://` + host + `/owner/repo.helper' '` + plant + `'`},
		runnerv1.Step{Name: "spec", Run: `exit 99`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?"}},
		runnerv1.Step{Name: "implement", Run: `
test "$(git rev-parse HEAD~1)" = "` + initialBaseSHA + `"
grep -q "agent spec version" README.md
printf 'Restored the pinned base.\n' > "$JIDOKA_DIR/result.md"
`},
	)
	request.ResumeFromStep = "implement"
	request.Checkpoint = checkpoint
	result, _ := remote.run(t, request, fetchToken)
	if result.State != StateSucceeded || result.Report == nil || result.Report.Summary != "Restored the pinned base." {
		t.Fatalf("result = %+v", result)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("the runner's git started the helper a step wrote into .git/config: %v", err)
	}
}

// With a token the remote refuses, the resume fails and says which commit it
// could not fetch, and the token shows nowhere.
func TestAResumeThatCannotFetchTheCheckpointBaseSaysWhichAndHidesTheToken(t *testing.T) {
	remote := servePrivateRemote(t)
	checkpoint, initialBaseSHA := remote.pauseAtGateThenForcePush(t)
	const wrongToken = "wrong-token-0123456789abcdef"
	// The checkout needs no token, so only the runner's fetch meets the
	// wrong one.
	request := remote.request(
		runnerv1.Step{Name: "checkout", Run: `git clone --quiet --depth=1 'file://` + remote.bare + `' . && git remote set-url origin '` + remote.url + `' && git switch -c "$JIDOKA_BRANCH"`},
		runnerv1.Step{Name: "spec", Run: `exit 99`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?"}},
		runnerv1.Step{Name: "implement", Run: `echo "$JIDOKA_FORGE_TOKEN"`},
	)
	request.ResumeFromStep = "implement"
	request.Checkpoint = checkpoint
	result, output := remote.run(t, request, wrongToken)
	if result.State != StateFailed || result.FailedStep != "implement" ||
		!strings.Contains(result.Error, "fetch base commit "+initialBaseSHA) || !strings.Contains(result.Error, "Authentication failed") {
		t.Fatalf("result = %+v", result)
	}
	report := ""
	if result.Report != nil {
		report = result.Report.Summary
	}
	for _, secret := range []string{wrongToken, fetchToken} {
		if strings.Contains(output+result.Error+report, secret) {
			t.Errorf("%q shows in output %q, error %q or report %q", secret, output, result.Error, report)
		}
	}
}
