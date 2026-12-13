package runner

import (
	"encoding/pem"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
)

// privateForge is a private HTTPS git server, git http-backend behind basic
// auth, that serves a commit asked for by its SHA as GitHub does.
type privateForge struct {
	bare   string // the repository on disk, which tests push to directly
	repo   string // host/owner/name, the job's repository
	url    string // https://host/owner/name.git
	caFile string // the server's certificate, for GIT_SSL_CAINFO
}

const privateForgeToken = "ghs_privateForgeToken0123456789"

func newPrivateForge(t *testing.T) privateForge {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	root := t.TempDir()
	bare := filepath.Join(root, "owner", "repo.git")
	runTestGit(t, root, "clone", "--quiet", "--bare", initBareRemote(t), bare)
	runTestGit(t, bare, "config", "uploadpack.allowAnySHA1InWant", "true")
	backend := &cgi.Handler{
		Path: gitPath,
		Args: []string{"http-backend"},
		Env:  []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1"},
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, password, ok := r.BasicAuth(); !ok || user != "x-access-token" || password != privateForgeToken {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	repo := parsed.Host + "/owner/repo"
	if _, err := forge.ParseRepo(repo); err != nil {
		t.Fatal(err)
	}
	return privateForge{bare: bare, repo: repo, url: "https://" + repo + ".git", caFile: caFile}
}

// request is a run of the job on the private forge.
func (f privateForge) request(steps ...runnerv1.Step) runnerv1.RunRequest {
	request := stepsRequest(steps...)
	request.Repository = f.repo
	request.Vars = map[string]string{"repo": f.repo}
	request.ForgeKind = forge.KindForgejo
	return request
}

// run runs request with token as the job's forge token.
func (f privateForge) run(t *testing.T, request runnerv1.RunRequest, token string) (RunResult, string) {
	t.Helper()
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{
		Request:     request,
		Root:        root,
		GitHubToken: token,
		Environment: []string{"PATH=" + os.Getenv("PATH"), "GIT_SSL_CAINFO=" + f.caFile},
		Home:        filepath.Join(root, "home"),
	})
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	return RunSteps(t.Context(), request, workspace, data), filepath.Join(data, "runs", request.RunID, "events.jsonl")
}

// pauseThenForcePush pauses a run at a gate with one commit on the base, then
// force-pushes the base branch so that base is on no branch any more. It
// returns the paused run's checkpoint and the base it pinned.
func (f privateForge) pauseThenForcePush(t *testing.T) (*runnerv1.Checkpoint, string) {
	t.Helper()
	paused, _ := f.run(t, f.request(
		runnerv1.Step{Name: "checkout", Run: `git clone --quiet '` + f.url + `' . && git switch -c "$JIDOKA_BRANCH"`},
		runnerv1.Step{Name: "spec", Run: `
printf 'agent spec version\n' > README.md
git add README.md
git commit -m "Agent modifies README"
printf 'Spec details\n' > "$JIDOKA_DIR/spec.md"
`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "spec.md"}},
		runnerv1.Step{Name: "implement", Run: `true`},
	), privateForgeToken)
	if paused.State != StateWaiting || paused.Checkpoint == nil {
		t.Fatalf("paused run = %+v", paused)
	}
	base := runTestGit(t, f.bare, "rev-parse", "main")
	if paused.Checkpoint.BaseSHA != base {
		t.Fatalf("BaseSHA = %q, want %q", paused.Checkpoint.BaseSHA, base)
	}

	rewrite := t.TempDir()
	runTestGit(t, rewrite, "clone", "--quiet", f.bare, ".")
	runTestGit(t, rewrite, "checkout", "--quiet", "--orphan", "rewritten")
	if err := os.WriteFile(filepath.Join(rewrite, "README.md"), []byte("rewritten history\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, rewrite, "add", "README.md")
	runTestGit(t, rewrite, "commit", "--quiet", "-m", "Rewrite history")
	runTestGit(t, rewrite, "push", "--quiet", "--force", "origin", "rewritten:main")
	if branches := runTestGit(t, f.bare, "branch", "--contains", base); branches != "" {
		t.Fatalf("the pinned base is still on %q", branches)
	}
	return paused.Checkpoint, base
}

// resume resumes the paused job from implement in a fresh workspace whose
// checkout runs checkout.
func (f privateForge) resume(t *testing.T, checkpoint *runnerv1.Checkpoint, base, checkout, token string) (RunResult, string) {
	t.Helper()
	request := f.request(
		runnerv1.Step{Name: "checkout", Run: checkout},
		runnerv1.Step{Name: "spec", Run: `exit 99`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "spec.md"}},
		runnerv1.Step{Name: "implement", Run: `
test "$(git rev-parse HEAD~1)" = "` + base + `"
grep -q "agent spec version" README.md
printf 'Restored the pinned base.\n' > "$JIDOKA_DIR/result.md"
`},
	)
	request.ResumeFromStep = "implement"
	request.Checkpoint = checkpoint
	return f.run(t, request, token)
}

// A job paused at a gate on a private repository resumes after its base
// branch was force-pushed: the runner fetches the pinned base, which no branch
// has any more, with the job's token.
func TestAResumeFetchesTheBaseFromAPrivateRepositoryWithTheJobsToken(t *testing.T) {
	f := newPrivateForge(t)
	checkpoint, base := f.pauseThenForcePush(t)
	shallow := `git clone --quiet --depth=1 '` + f.url + `' . && git switch -c "$JIDOKA_BRANCH"`
	resumed, _ := f.resume(t, checkpoint, base, shallow, privateForgeToken)
	if resumed.State != StateSucceeded || resumed.Report == nil || resumed.Report.Summary != "Restored the pinned base." {
		t.Fatalf("resumed run = %+v", resumed)
	}
}

// With a token the forge refuses, the resume fails and says which commit it
// could not fetch, and the token is in neither the run's output nor its
// report.
func TestAResumeThatCannotFetchTheBaseSaysWhichCommitAndHidesTheToken(t *testing.T) {
	f := newPrivateForge(t)
	checkpoint, base := f.pauseThenForcePush(t)
	const wrong = "ghs_revokedToken9876543210"
	// The step clones from disk, so only the runner's own fetch meets the forge.
	checkout := `git clone --quiet --depth=1 'file://` + f.bare + `' . && git remote set-url origin '` + f.url + `' && git switch -c "$JIDOKA_BRANCH"`
	resumed, events := f.resume(t, checkpoint, base, checkout, wrong)
	if resumed.State != StateFailed || !strings.Contains(resumed.Error, "restore checkpoint: resolve checkpoint base commit "+base) ||
		!strings.Contains(resumed.Error, "fetch base commit "+base+" from origin") {
		t.Fatalf("resumed run = %+v", resumed)
	}
	log, err := os.ReadFile(events)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(resumed.Error, wrong) || strings.Contains(string(log), wrong) || (resumed.Report != nil && strings.Contains(resumed.Report.Summary, wrong)) {
		t.Fatalf("the token leaked: error %q, events %s", resumed.Error, log)
	}
}

// A helper a step names in .git/config never runs from the runner's git, even
// when that git fetches with the job's token.
func TestTheRunnersFetchStartsNoHelperAStepNamed(t *testing.T) {
	f := newPrivateForge(t)
	checkpoint, base := f.pauseThenForcePush(t)
	marker := filepath.Join(t.TempDir(), "helper-ran")
	host, _, _ := strings.Cut(f.repo, "/")
	checkout := `git clone --quiet --depth=1 '` + f.url + `' . && git switch -c "$JIDOKA_BRANCH" &&
git config credential.helper '!touch ` + marker + `.any' &&
git config 'credential.https://` + host + `.helper' '!touch ` + marker + `.host' &&
git config 'credential.` + f.url + `.helper' '!touch ` + marker + `.repo' &&
git config credential.useHttpPath false`
	resumed, _ := f.resume(t, checkpoint, base, checkout, privateForgeToken)
	if resumed.State != StateSucceeded {
		t.Fatalf("resumed run = %+v", resumed)
	}
	for _, suffix := range []string{".any", ".host", ".repo"} {
		if _, err := os.Stat(marker + suffix); !os.IsNotExist(err) {
			t.Fatalf("the helper a step named ran (%s): %v", suffix, err)
		}
	}
}
