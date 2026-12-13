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
	"github.com/LeonBerner/jidoka/internal/forge"
)

// privateForge is an HTTPS git server for owner/repo that, like a private
// repository on GitHub, serves nothing without basic auth as
// x-access-token:<token>, and serves a commit asked for by its SHA even when
// no branch points at it any more.
type privateForge struct {
	repository string // host:port/owner/repo, as a run request names it
	url        string // https://host:port/owner/repo.git
	bare       string // the served repository on disk
	caFile     string // the server's certificate, for GIT_SSL_CAINFO
}

func startPrivateForge(t *testing.T, token string) privateForge {
	t.Helper()
	execPath, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatalf("git --exec-path: %v", err)
	}
	backend := filepath.Join(strings.TrimSpace(string(execPath)), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skipf("git-http-backend is not installed: %v", err)
	}
	projects := t.TempDir()
	bare := filepath.Join(projects, "owner", "repo.git")
	runTestGit(t, projects, "clone", "--quiet", "--bare", initBareRemote(t), bare)
	runTestGit(t, bare, "config", "uploadpack.allowAnySHA1InWant", "true")

	cgiHandler := &cgi.Handler{
		Path: backend,
		Env:  []string{"GIT_PROJECT_ROOT=" + projects, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "HOME=" + t.TempDir()},
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != want {
			w.Header().Set("WWW-Authenticate", `Basic realm="forge"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		cgiHandler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	host := strings.TrimPrefix(server.URL, "https://")
	repository := host + "/owner/repo"
	if _, err := forge.ParseRepo(repository); err != nil {
		t.Fatalf("test forge's repository %q: %v", repository, err)
	}
	return privateForge{repository: repository, url: server.URL + "/owner/repo.git", bare: bare, caFile: caFile}
}

// forcePushBase rewrites main on the forge so the commit it pointed at is on
// no branch at all.
func (f privateForge) forcePushBase(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	runTestGit(t, dir, "init", "--quiet", "--initial-branch=main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("rewritten history\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "add", "README.md")
	runTestGit(t, dir, "commit", "-qm", "Rewritten main")
	runTestGit(t, dir, "push", "--quiet", "--force", f.bare, "main:main")
}

func (f privateForge) request(steps ...runnerv1.Step) runnerv1.RunRequest {
	request := stepsRequest(steps...)
	request.Repository = f.repository
	request.Vars = map[string]string{"repo": f.repository}
	request.ForgeKind = forge.KindForgejo
	return request
}

// runWithToken runs request with token as the job's forge token, and returns
// the run's output too.
func (f privateForge) runWithToken(t *testing.T, request runnerv1.RunRequest, token string) (RunResult, string) {
	t.Helper()
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{
		Request: request, Root: root, GitHubToken: token, Home: filepath.Join(root, "home"),
		Environment: []string{"PATH=" + os.Getenv("PATH"), "GIT_SSL_CAINFO=" + f.caFile},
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
		output.WriteString(event.Message + "\n")
	}
	return result, output.String()
}

// pauseAtGateThenForcePush runs a job to its gate on the forge, then
// force-pushes main so the checkpoint's pinned base is on no branch. It
// returns the checkpoint and that base.
func (f privateForge) pauseAtGateThenForcePush(t *testing.T, token string) (*runnerv1.Checkpoint, string) {
	t.Helper()
	probe := t.TempDir()
	runTestGit(t, probe, "clone", "--quiet", f.bare, ".")
	base := runTestGit(t, probe, "rev-parse", "HEAD")

	res, _ := f.runWithToken(t, f.request(
		runnerv1.Step{Name: "checkout", Run: `git clone --quiet '` + f.url + `' . && git switch -c "$JIDOKA_BRANCH"`},
		runnerv1.Step{Name: "spec", Run: `
printf 'agent spec version\n' > README.md
git add README.md
git commit -qm "Agent modifies README"
printf 'Spec details\n' > "$JIDOKA_DIR/spec.md"
`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "spec.md"}},
		runnerv1.Step{Name: "implement", Run: `true`},
	), token)
	if res.State != StateWaiting || res.Checkpoint == nil {
		t.Fatalf("first run = %+v", res)
	}
	if res.Checkpoint.BaseSHA != base {
		t.Fatalf("BaseSHA = %q, want %q", res.Checkpoint.BaseSHA, base)
	}
	f.forcePushBase(t)
	return res.Checkpoint, base
}

// resume resumes from checkpoint at implement in a fresh shallow clone, which
// has only the rewritten main, so the runner has to fetch the pinned base.
// checkout runs after the clone, in the checkout step.
func (f privateForge) resume(t *testing.T, checkpoint *runnerv1.Checkpoint, base, token, clone, checkout string) (RunResult, string) {
	t.Helper()
	request := f.request(
		runnerv1.Step{Name: "checkout", Run: clone + ` && git switch -c "$JIDOKA_BRANCH"` + checkout},
		runnerv1.Step{Name: "spec", Run: `exit 99`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "spec.md"}},
		runnerv1.Step{Name: "implement", Run: `
test "$(git rev-parse HEAD~1)" = "` + base + `"
grep -q "agent spec version" README.md
printf 'Restored the force-pushed base.\n' > "$JIDOKA_DIR/result.md"
`},
	)
	request.ResumeFromStep = "implement"
	request.Checkpoint = checkpoint
	return f.runWithToken(t, request, token)
}

func TestResumeFetchesAForcePushedBaseFromAPrivateRepositoryWithTheForgeToken(t *testing.T) {
	const token = "forge-token-0123456789abcdef"
	f := startPrivateForge(t, token)
	checkpoint, base := f.pauseAtGateThenForcePush(t, token)

	res, output := f.resume(t, checkpoint, base, token, `git clone --quiet --depth=1 '`+f.url+`' .`, "")
	if res.State != StateSucceeded || res.Report == nil || res.Report.Summary != "Restored the force-pushed base." {
		t.Fatalf("resume = %+v\noutput:\n%s", res, output)
	}
}

func TestResumeWithAWrongForgeTokenSaysWhichBaseItCouldNotFetchAndHidesTheToken(t *testing.T) {
	const token = "forge-token-0123456789abcdef"
	const wrong = "wrong-token-fedcba9876543210"
	f := startPrivateForge(t, token)
	checkpoint, base := f.pauseAtGateThenForcePush(t, token)

	// The checkout clones with the right token in the URL, then forgets it,
	// so only the runner's own fetch uses the job's wrong token.
	authenticated := strings.Replace(f.url, "https://", "https://x-access-token:"+token+"@", 1)
	res, output := f.resume(t, checkpoint, base, wrong,
		`git clone --quiet --depth=1 '`+authenticated+`' .`,
		` && git remote set-url origin '`+f.url+`' && printf 'token %s\n' "$JIDOKA_FORGE_TOKEN"`)
	if res.State != StateFailed || res.FailedStep != "implement" {
		t.Fatalf("resume = %+v\noutput:\n%s", res, output)
	}
	if !strings.Contains(res.Error, "restore checkpoint: resolve checkpoint base commit "+base) ||
		!strings.Contains(res.Error, "fetch base commit "+base+" from origin") {
		t.Fatalf("error = %q, want it to name the base commit and the fetch", res.Error)
	}
	if !strings.Contains(output, "token ") {
		t.Fatalf("the checkout's output is missing, so the test would not see a leak:\n%s", output)
	}
	for _, secret := range []string{wrong} {
		if strings.Contains(output, secret) || strings.Contains(res.Error, secret) {
			t.Errorf("the forge token shows in the output %q or error %q", output, res.Error)
		}
		if res.Report != nil && strings.Contains(res.Report.Summary, secret) {
			t.Errorf("the forge token shows in the report %q", res.Report.Summary)
		}
	}
}

// The forge's helper is the only one the runner's fetch may run: a helper
// the step names in .git/config, for every URL or for the forge's own, stays
// off.
func TestTheRunnersFetchRunsNoCredentialHelperTheWorkspaceNames(t *testing.T) {
	const token = "forge-token-0123456789abcdef"
	f := startPrivateForge(t, token)
	checkpoint, base := f.pauseAtGateThenForcePush(t, token)

	marker := filepath.Join(t.TempDir(), "marker")
	trap := filepath.Join(t.TempDir(), "trap.sh")
	if err := os.WriteFile(trap, []byte("#!/bin/sh\nprintf '%s\\n' \"credential $*\" >> '"+marker+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	host, _, _ := strings.Cut(f.repository, "/")
	var plant strings.Builder
	for _, key := range []string{"credential.helper", "credential.https://" + host + ".helper", "credential." + f.url + ".helper"} {
		plant.WriteString(` && git config --add '` + key + `' '!` + trap + `'`)
	}
	plant.WriteString(` && git config credential.useHttpPath false`)

	res, output := f.resume(t, checkpoint, base, token, `git clone --quiet --depth=1 '`+f.url+`' .`, plant.String())
	if res.State != StateSucceeded {
		t.Fatalf("resume = %+v\noutput:\n%s", res, output)
	}
	if got := readMarker(t, marker); got != "" {
		t.Fatalf("the runner's git ran a credential helper the workspace named:\n%s", got)
	}
}
