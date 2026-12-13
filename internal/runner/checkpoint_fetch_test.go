package runner

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/pem"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
)

// privateRemote is a git server over https that serves its repositories
// only to x-access-token with the token, as a private repository on a forge
// does.
type privateRemote struct {
	host   string        // host:port, as a RepoRef names it
	root   string        // where owner/name.git live on disk
	caFile string        // the server's certificate, for GIT_SSL_CAINFO
	asked  *atomic.Int32 // requests that carried credentials
}

func newPrivateRemote(t *testing.T, token string) privateRemote {
	t.Helper()
	backend, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skipf("git --exec-path: %v", err)
	}
	backendPath := filepath.Join(strings.TrimSpace(string(backend)), "git-http-backend")
	if _, err := os.Stat(backendPath); err != nil {
		t.Skipf("no git-http-backend: %v", err)
	}
	root := t.TempDir()
	asked := &atomic.Int32{}
	gitBackend := &cgi.Handler{Path: backendPath, Env: []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(),
		"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
	}}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("Authorization")
		if got != "" {
			asked.Add(1)
		}
		if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		gitBackend.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	return privateRemote{host: strings.TrimPrefix(server.URL, "https://"), root: root, caFile: caFile, asked: asked}
}

// repository makes owner/name.git with one commit on main, and serves any
// commit asked for by its SHA, as GitHub does.
func (p privateRemote) repository(t *testing.T, owner, name string) (bare, repo string) {
	t.Helper()
	bare = filepath.Join(p.root, owner, name+".git")
	if err := os.MkdirAll(filepath.Dir(bare), 0o755); err != nil {
		t.Fatal(err)
	}
	seeded := initBareRemote(t)
	runTestGit(t, filepath.Dir(bare), "clone", "--quiet", "--bare", seeded, bare)
	runTestGit(t, bare, "config", "uploadpack.allowAnySHA1InWant", "true")
	return bare, p.host + "/" + owner + "/" + name
}

func (p privateRemote) url(repo string) string { return "https://" + repo + ".git" }

// forcePushNewMain replaces main on bare with a commit that shares no history,
// so the commit main pointed at is on no branch.
func forcePushNewMain(t *testing.T, bare string) {
	t.Helper()
	other := t.TempDir()
	runTestGit(t, other, "init", "--quiet", "--initial-branch=main")
	if err := os.WriteFile(filepath.Join(other, "README.md"), []byte("rewritten history\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, other, "add", "README.md")
	runTestGit(t, other, "commit", "--quiet", "-m", "Rewrite main")
	runTestGit(t, other, "push", "--quiet", "--force", bare, "main")
}

// forgeRequest is a request for repo, a repository on a forge at a host of
// the test's own.
func forgeRequest(repo string, steps ...runnerv1.Step) runnerv1.RunRequest {
	request := stepsRequest(steps...)
	request.Repository = repo
	request.ForgeKind = forge.KindForgejo
	request.Vars = map[string]string{"repo": repo}
	return request
}

func runWithToken(t *testing.T, request runnerv1.RunRequest, token, caFile string) (RunResult, string) {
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
	result := RunSteps(t.Context(), request, workspace, dataDirectory)
	var output strings.Builder
	for _, event := range readEvents(t, filepath.Join(dataDirectory, "runs", request.RunID, "events.jsonl")) {
		output.WriteString(event.Message + "\n")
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

// pauseAtGate runs a job on repo that commits once and waits at a gate, and
// returns its checkpoint.
func pauseAtGate(t *testing.T, remote privateRemote, repo, token string) *runnerv1.Checkpoint {
	t.Helper()
	request := forgeRequest(repo,
		runnerv1.Step{Name: "checkout", Run: `git clone --quiet '` + remote.url(repo) + `' . && git switch -c "$JIDOKA_BRANCH"`},
		runnerv1.Step{Name: "spec", Run: `
printf 'agent spec version\n' > README.md
git add README.md
git commit -m "Agent modifies README"
printf 'Spec details\n' > "$JIDOKA_DIR/spec.md"
`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "spec.md"}},
		runnerv1.Step{Name: "implement", Run: `true`},
	)
	result, _ := runWithToken(t, request, token, remote.caFile)
	if result.State != StateWaiting || result.Checkpoint == nil || result.Checkpoint.BaseSHA == "" {
		t.Fatalf("pause at gate = %+v", result)
	}
	return result.Checkpoint
}

// resumeRequest resumes checkpoint after checkout, which runs checkoutRun.
func resumeRequest(repo, checkoutRun string, checkpoint *runnerv1.Checkpoint) runnerv1.RunRequest {
	request := forgeRequest(repo,
		runnerv1.Step{Name: "checkout", Run: checkoutRun},
		runnerv1.Step{Name: "spec", Run: `exit 99`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "spec.md"}},
		runnerv1.Step{Name: "implement", Run: `
test "$(git rev-parse HEAD~1)" = "` + checkpoint.BaseSHA + `"
grep -q "agent spec version" README.md
printf 'Restored the base from the private remote.\n' > "$JIDOKA_DIR/result.md"
`},
	)
	request.ResumeFromStep = "implement"
	request.Checkpoint = checkpoint
	return request
}

func TestResumeFetchesAForcePushedBaseFromAPrivateRepositoryWithTheForgeToken(t *testing.T) {
	const token = "forge-token-0123456789abcdef"
	remote := newPrivateRemote(t, token)
	bare, repo := remote.repository(t, "owner", "repo")
	checkpoint := pauseAtGate(t, remote, repo, token)
	forcePushNewMain(t, bare)

	// A step points the repository's own helpers at a program, which the
	// runner's git must never start, even when it sends credentials.
	marker := filepath.Join(t.TempDir(), "helper-ran")
	evil := `!touch '` + marker + `'; echo`
	shallow := `git clone --quiet --depth=1 '` + remote.url(repo) + `' . && git switch -c "$JIDOKA_BRANCH" &&
git cat-file -e '` + checkpoint.BaseSHA + `^{commit}' 2>/dev/null && { echo "the base is already here" >&2; exit 1; }
git config credential.helper "` + evil + `" &&
git config 'credential.https://` + remote.host + `.helper' "` + evil + `" &&
git config 'credential.https://` + remote.host + `/owner/repo.git.helper' "` + evil + `"`
	result, output := runWithToken(t, resumeRequest(repo, shallow, checkpoint), token, remote.caFile)
	if result.State != StateSucceeded || result.Report == nil || result.Report.Summary != "Restored the base from the private remote." {
		t.Fatalf("resume = %+v\n%s", result, output)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the runner's git started a credential helper the repository named")
	}
}

func TestResumeThatCannotFetchTheBaseSaysWhichAndHidesTheToken(t *testing.T) {
	const token = "forge-token-0123456789abcdef"
	remote := newPrivateRemote(t, token)
	bare, repo := remote.repository(t, "owner", "repo")
	_, other := remote.repository(t, "owner", "other")
	checkpoint := pauseAtGate(t, remote, repo, token)
	forcePushNewMain(t, bare)

	for _, tc := range []struct {
		name, token, origin string
	}{
		// The step clones without the forge, so only the runner's fetch asks.
		{"a token the forge refuses", "wrong-token-0123456789abcdef", remote.url(repo)},
		// origin is some other repository, even on the same host, which the
		// forge's helper gives no token.
		{"origin that is not the job's repository", token, remote.url(other)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			remote.asked.Store(0)
			checkout := `git clone --quiet --depth=1 'file://` + bare + `' . && git remote set-url origin '` + tc.origin + `' && git switch -c "$JIDOKA_BRANCH"`
			result, output := runWithToken(t, resumeRequest(repo, checkout, checkpoint), tc.token, remote.caFile)
			if result.State != StateFailed || !strings.Contains(result.Error, "fetch base commit "+checkpoint.BaseSHA) {
				t.Fatalf("resume = %+v\n%s", result, output)
			}
			report := result.Error
			if result.Report != nil {
				report += result.Report.Summary
			}
			for _, secret := range []string{tc.token, token} {
				if strings.Contains(report+output, secret) {
					t.Errorf("%q shows in the error %q or output %q", secret, result.Error, output)
				}
			}
			if tc.token == token && remote.asked.Load() > 0 {
				t.Errorf("origin got credentials %d times", remote.asked.Load())
			}
		})
	}
}
