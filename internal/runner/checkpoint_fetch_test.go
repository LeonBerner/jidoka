package runner

import (
	"encoding/json"
	"encoding/pem"
	"io/fs"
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

// privateGitServer serves the bare repository owner/repo.git over HTTPS
// through git http-backend, to a client that sends x-access-token:token as
// basic auth and to nobody else. It returns the bare repository, the
// repository as a run request names it, and a CA file git trusts the server
// with.
func privateGitServer(t *testing.T, token string) (bare, repository, caFile string) {
	t.Helper()
	root := t.TempDir()
	bare = filepath.Join(root, "owner", "repo.git")
	if err := os.MkdirAll(filepath.Dir(bare), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(initBareRemote(t), bare); err != nil {
		t.Fatal(err)
	}
	// As GitHub does, serve a commit asked for by its SHA even when no branch
	// points at it any more.
	runTestGit(t, bare, "config", "uploadpack.allowAnySHA1InWant", "true")
	backend := &cgi.Handler{
		Path: filepath.Join(runTestGit(t, root, "--exec-path"), "git-http-backend"),
		Env: []string{
			"GIT_PROJECT_ROOT=" + root,
			"GIT_HTTP_EXPORT_ALL=1",
			"GIT_CONFIG_NOSYSTEM=1",
			"GIT_CONFIG_GLOBAL=" + os.DevNull,
			"HOME=" + root,
		},
		InheritEnv: []string{"PATH"},
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, password, ok := r.BasicAuth(); !ok || user != "x-access-token" || password != token {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	caFile = filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	return bare, strings.TrimPrefix(server.URL, "https://") + "/owner/repo", caFile
}

// runWithToken runs request in a workspace whose steps get token as the forge
// token and trust caFile, and returns the run's data directory too.
func runWithToken(t *testing.T, request runnerv1.RunRequest, token, caFile string) (RunResult, string) {
	t.Helper()
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{
		Request:     request,
		Root:        root,
		GitHubToken: token,
		Environment: []string{"PATH=" + os.Getenv("PATH"), "GIT_SSL_CAINFO=" + caFile},
		Home:        filepath.Join(root, "home"),
	})
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	return RunSteps(t.Context(), request, workspace, data), data
}

// forcePushBaseAway rewrites bare's main so the commit it pointed at is on no
// branch.
func forcePushBaseAway(t *testing.T, bare string) {
	t.Helper()
	pusher := t.TempDir()
	runTestGit(t, pusher, "clone", "--quiet", bare, ".")
	if err := os.WriteFile(filepath.Join(pusher, "README.md"), []byte("rewritten history\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, pusher, "commit", "--quiet", "--amend", "--all", "-m", "Rewritten base")
	runTestGit(t, pusher, "push", "--quiet", "--force", "origin", "main")
}

// gatedRun pauses at a gate after a step commits on top of the base, with
// the repository cloned from cloneURL.
func gatedRun(t *testing.T, repository, cloneURL, token, caFile string) *runnerv1.Checkpoint {
	t.Helper()
	request := stepsRequest(
		runnerv1.Step{Name: "checkout", Run: `git clone --quiet '` + cloneURL + `' . && git switch -c "$JIDOKA_BRANCH"`},
		runnerv1.Step{Name: "spec", Run: `
printf 'agent spec version\n' > README.md
git commit --quiet -am "Agent modifies README"
printf 'Spec details\n' > "$JIDOKA_DIR/spec.md"
`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "spec.md"}},
		runnerv1.Step{Name: "implement", Run: `true`},
	)
	request.Repository, request.ForgeKind = repository, forge.KindForgejo
	result, _ := runWithToken(t, request, token, caFile)
	if result.State != StateWaiting || result.Checkpoint == nil || result.Checkpoint.BaseSHA == "" {
		t.Fatalf("gated run = %+v", result)
	}
	return result.Checkpoint
}

func TestResumeFetchesAForcePushedBaseFromAPrivateRepositoryWithTheJobsToken(t *testing.T) {
	const token = "s3cret-forge-token"
	bare, repository, caFile := privateGitServer(t, token)
	url := "https://" + repository + ".git"
	checkpoint := gatedRun(t, repository, url, token, caFile)
	forcePushBaseAway(t, bare)

	// The resume clones shallow, so the pinned base is in neither the clone
	// nor any branch, and the runner must fetch it by its SHA. The step also
	// names helpers of its own in .git/config, which the runner's git must
	// never start.
	host := strings.SplitN(repository, "/", 2)[0]
	marker := filepath.Join(t.TempDir(), "helper-ran")
	trap := `!touch '` + marker + `'; false`
	request := stepsRequest(
		runnerv1.Step{Name: "checkout", Run: `git clone --quiet --depth=1 '` + url + `' . && git switch -c "$JIDOKA_BRANCH" &&
git config credential.helper "` + trap + `" &&
git config 'credential.https://` + host + `.helper' "` + trap + `" &&
git config 'credential.` + url + `.helper' "` + trap + `"`},
		runnerv1.Step{Name: "spec", Run: `exit 99`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "spec.md"}},
		runnerv1.Step{Name: "implement", Run: `
test "$(git rev-parse HEAD~1)" = "` + checkpoint.BaseSHA + `"
grep -q "agent spec version" README.md
printf 'Restored the force-pushed base.\n' > "$JIDOKA_DIR/result.md"
`},
	)
	request.Repository, request.ForgeKind = repository, forge.KindForgejo
	request.ResumeFromStep = "implement"
	request.Checkpoint = checkpoint

	result, _ := runWithToken(t, request, token, caFile)
	if result.State != StateSucceeded || result.Report == nil || result.Report.Summary != "Restored the force-pushed base." {
		t.Fatalf("resume = %+v", result)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("the runner's git started a helper from .git/config: %v", err)
	}
}

func TestResumeWithAWrongTokenSaysWhichBaseItCouldNotFetchAndHidesTheToken(t *testing.T) {
	const token, wrong = "s3cret-forge-token", "wrong-forge-token"
	bare, repository, caFile := privateGitServer(t, token)
	url := "https://" + repository + ".git"
	checkpoint := gatedRun(t, repository, url, token, caFile)
	forcePushBaseAway(t, bare)

	// The step clones from disk, so only the runner's fetch reaches the
	// server, with the wrong token.
	request := stepsRequest(
		runnerv1.Step{Name: "checkout", Run: `git clone --quiet --depth=1 'file://` + bare + `' . && git remote set-url origin '` + url + `' && git switch -c "$JIDOKA_BRANCH"`},
		runnerv1.Step{Name: "spec", Run: `exit 99`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "spec.md"}},
		runnerv1.Step{Name: "implement", Run: `echo "must not run" > "$JIDOKA_DIR/result.md"`},
	)
	request.Repository, request.ForgeKind = repository, forge.KindForgejo
	request.ResumeFromStep = "implement"
	request.Checkpoint = checkpoint

	result, data := runWithToken(t, request, wrong, caFile)
	if result.State != StateFailed || result.FailedStep != "implement" ||
		!strings.Contains(result.Error, "fetch base commit "+checkpoint.BaseSHA+" from origin") {
		t.Fatalf("resume = %+v", result)
	}
	report, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(report), wrong) {
		t.Fatalf("the result shows the token: %s", report)
	}
	err = filepath.WalkDir(data, func(path string, entry fs.DirEntry, err error) error {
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
