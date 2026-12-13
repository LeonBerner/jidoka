package runner

import (
	"encoding/base64"
	"encoding/json"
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
	"github.com/LeonBerner/jidoka/internal/forge"
)

// privateRemote is a git server over HTTPS that, like a private repository on
// a forge, serves owner/repo only to basic auth as x-access-token:<token>. It
// serves a commit asked for by its SHA even when no branch points at it, as
// GitHub does.
type privateRemote struct {
	bare       string // the repository on disk, for pushing to it directly
	url        string // https://127.0.0.1:<port>/owner/repo.git
	repository string // 127.0.0.1:<port>/owner/repo, the job's repository
	caFile     string // the server's certificate, for git to trust
}

func startPrivateRemote(t *testing.T, token string) privateRemote {
	t.Helper()
	execPath := runTestGit(t, t.TempDir(), "--exec-path")
	backend := filepath.Join(execPath, "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skipf("git-http-backend is not installed: %v", err)
	}
	source := initBareRemote(t)
	root := t.TempDir()
	bare := filepath.Join(root, "owner", "repo.git")
	if err := os.MkdirAll(filepath.Dir(bare), 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, root, "clone", "--quiet", "--bare", source, bare)
	runTestGit(t, bare, "config", "uploadpack.allowAnySHA1InWant", "true")

	git := &cgi.Handler{
		Path: backend,
		Env:  []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "HOME=" + t.TempDir()},
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, password, ok := r.BasicAuth(); !ok || user != "x-access-token" || password != token {
			w.Header().Set("WWW-Authenticate", `Basic realm="private"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		git.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	caFile := filepath.Join(t.TempDir(), "ca.pem")
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(caFile, certificate, 0o644); err != nil {
		t.Fatal(err)
	}
	host := strings.TrimPrefix(server.URL, "https://")
	return privateRemote{bare: bare, url: server.URL + "/owner/repo.git", repository: host + "/owner/repo", caFile: caFile}
}

// basicAuthHeader is how a test step clones the remote with a token of its
// own, without the job's credential helper.
func basicAuthHeader(token string) string {
	return "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
}

// forcePushUnrelatedMain replaces main on the remote with a new root commit,
// so the commit main pointed at is on no branch any more.
func forcePushUnrelatedMain(t *testing.T, bare string) {
	t.Helper()
	rewrite := t.TempDir()
	runTestGit(t, rewrite, "init", "--quiet", "--initial-branch=main")
	if err := os.WriteFile(filepath.Join(rewrite, "README.md"), []byte("rewritten history\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, rewrite, "add", "README.md")
	runTestGit(t, rewrite, "commit", "-qm", "Rewritten main")
	runTestGit(t, rewrite, "push", "--quiet", "--force", bare, "main:main")
}

// pauseAtGateOnPrivateRemote runs a job against remote that commits and
// pauses at a gate, then force-pushes main so the checkpoint's base is on no
// branch. It returns the checkpoint and its base.
func pauseAtGateOnPrivateRemote(t *testing.T, remote privateRemote, token string) (*runnerv1.Checkpoint, string) {
	t.Helper()
	request := privateRemoteRequest(remote,
		runnerv1.Step{Name: "checkout", Run: `git -c http.sslCAInfo='` + remote.caFile + `' clone --quiet '` + remote.url + `' . && git config http.sslCAInfo '` + remote.caFile + `' && git switch -c "$JIDOKA_BRANCH"`},
		runnerv1.Step{Name: "spec", Run: `
printf 'agent spec version\n' > README.md
git add README.md
git commit -qm "Agent modifies README"
printf 'Spec details\n' > "$JIDOKA_DIR/spec.md"
`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "spec.md"}},
		runnerv1.Step{Name: "implement", Run: `true`},
	)
	result := RunSteps(t.Context(), request, prepareWithToken(t, request, token), t.TempDir())
	if result.State != StateWaiting || result.Checkpoint == nil || result.Checkpoint.BaseSHA == "" {
		t.Fatalf("first run = %+v", result)
	}
	forcePushUnrelatedMain(t, remote.bare)
	return result.Checkpoint, result.Checkpoint.BaseSHA
}

func privateRemoteRequest(remote privateRemote, steps ...runnerv1.Step) runnerv1.RunRequest {
	request := stepsRequest(steps...)
	request.Repository = remote.repository
	request.ForgeKind = forge.KindForgejo
	return request
}

func prepareWithToken(t *testing.T, request runnerv1.RunRequest, token string) Workspace {
	t.Helper()
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{Request: request, Root: root, GitHubToken: token, Environment: []string{"PATH=" + os.Getenv("PATH")}, Home: filepath.Join(root, "home")})
	if err != nil {
		t.Fatal(err)
	}
	return workspace
}

// resumeStepsOnPrivateRemote resumes a paused job from a shallow clone, which
// has only the rewritten main. The clone drops the job's helper and sends its
// own header, so the runner's fetch of the base is the only git that uses the
// job's token. The checkout also plants credential helpers in .git/config,
// which the runner's git must never start.
func resumeStepsOnPrivateRemote(t *testing.T, remote privateRemote, cloneToken, baseSHA, marker string) []runnerv1.Step {
	t.Helper()
	trap := filepath.Join(t.TempDir(), "helper.sh")
	if err := os.WriteFile(trap, []byte("#!/bin/sh\nprintf 'helper %s\\n' \"$*\" >> '"+marker+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	host := strings.TrimSuffix(strings.TrimPrefix(remote.url, "https://"), "/owner/repo.git")
	checkout := `GIT_CONFIG_COUNT=0 git -c http.sslCAInfo='` + remote.caFile + `' -c http.extraHeader='` + basicAuthHeader(cloneToken) + `' clone --quiet --depth=1 '` + remote.url + `' . &&
git config http.sslCAInfo '` + remote.caFile + `' &&
git config credential.helper '!` + trap + ` plain' &&
git config credential.https://` + host + `.helper '!` + trap + ` host' &&
git config credential.https://` + host + `/owner/repo.helper '!` + trap + ` path' &&
git switch -c "$JIDOKA_BRANCH" &&
! git cat-file -e '` + baseSHA + `^{commit}'`
	return []runnerv1.Step{
		{Name: "checkout", Run: checkout},
		{Name: "spec", Run: `exit 99`},
		{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "spec.md"}},
		{Name: "implement", Run: `
test "$(git rev-parse HEAD~1)" = "` + baseSHA + `"
grep -q "agent spec version" README.md
printf 'Restored the base from the private remote.\n' > "$JIDOKA_DIR/result.md"
`},
	}
}

func TestResumeFetchesACheckpointBaseOnNoBranchFromAPrivateRemoteWithTheJobToken(t *testing.T) {
	const token = "s3cret-forge-token"
	remote := startPrivateRemote(t, token)
	checkpoint, baseSHA := pauseAtGateOnPrivateRemote(t, remote, token)

	marker := filepath.Join(t.TempDir(), "marker")
	request := privateRemoteRequest(remote, resumeStepsOnPrivateRemote(t, remote, token, baseSHA, marker)...)
	request.ResumeFromStep = "implement"
	request.Checkpoint = checkpoint
	result := RunSteps(t.Context(), request, prepareWithToken(t, request, token), t.TempDir())
	if result.State != StateSucceeded {
		t.Fatalf("resume = %+v", result)
	}
	if result.Report == nil || result.Report.Summary != "Restored the base from the private remote." {
		t.Fatalf("report = %+v", result.Report)
	}
	if got := readMarker(t, marker); got != "" {
		t.Fatalf("the runner's git started credential helpers the workspace configured:\n%s", got)
	}
}

func TestResumeWithAWrongTokenSaysWhichBaseItCouldNotFetchAndHidesTheToken(t *testing.T) {
	const token = "s3cret-forge-token"
	const wrong = "wrong-forge-token-value"
	remote := startPrivateRemote(t, token)
	checkpoint, baseSHA := pauseAtGateOnPrivateRemote(t, remote, token)

	marker := filepath.Join(t.TempDir(), "marker")
	request := privateRemoteRequest(remote, resumeStepsOnPrivateRemote(t, remote, token, baseSHA, marker)...)
	request.ResumeFromStep = "implement"
	request.Checkpoint = checkpoint
	data := t.TempDir()
	result := RunSteps(t.Context(), request, prepareWithToken(t, request, wrong), data)
	if result.State != StateFailed || result.FailedStep != "implement" {
		t.Fatalf("resume = %+v", result)
	}
	if !strings.Contains(result.Error, "restore checkpoint: resolve checkpoint base commit "+baseSHA) ||
		!strings.Contains(result.Error, "fetch base commit "+baseSHA) {
		t.Fatalf("error = %q, want it to name the base commit it could not fetch", result.Error)
	}
	if strings.Contains(result.Error, "could not read Username") {
		t.Fatalf("error = %q: the runner's git sent no credential", result.Error)
	}
	report, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	events, err := os.ReadFile(filepath.Join(data, "runs", request.RunID, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"result": string(report), "events": string(events)} {
		if strings.Contains(body, wrong) {
			t.Errorf("the run's %s holds the token:\n%s", name, body)
		}
	}
	if got := readMarker(t, marker); got != "" {
		t.Fatalf("the runner's git started credential helpers the workspace configured:\n%s", got)
	}
}

// The test server must really refuse a fetch without the token, or the tests
// above would pass without one.
func TestPrivateRemoteRefusesAFetchWithoutTheToken(t *testing.T) {
	remote := startPrivateRemote(t, "s3cret-forge-token")
	dir := t.TempDir()
	cmd := exec.Command("git", "-c", "http.sslCAInfo="+remote.caFile, "ls-remote", remote.url)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0"}
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "could not read Username") {
		t.Fatalf("ls-remote without a token = %v\n%s", err, out)
	}
}
