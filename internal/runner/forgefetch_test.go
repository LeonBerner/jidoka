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

const forgeFetchToken = "forge-fetch-token-0123456789abcdef"

// privateGitServer serves owner/repo.git over https with git http-backend,
// only to x-access-token with token, as a private forge repository does. It
// returns the repository's name for a RunRequest, its bare directory, and the
// file with the server's certificate, for GIT_SSL_CAINFO.
func privateGitServer(t *testing.T, token string) (repository, bare, caFile string) {
	t.Helper()
	root := t.TempDir()
	bare = filepath.Join(root, "owner", "repo.git")
	runTestGit(t, root, "clone", "--quiet", "--bare", initBareRemote(t), bare)
	// A commit no branch points at is still served by its SHA, as GitHub does.
	runTestGit(t, bare, "config", "uploadpack.allowAnySHA1InWant", "true")
	execPath, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{
		Path: filepath.Join(strings.TrimSpace(string(execPath)), "git-http-backend"),
		Env:  []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1"},
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, password, ok := r.BasicAuth(); !ok || user != "x-access-token" || password != token {
			w.Header().Set("WWW-Authenticate", `Basic realm="forge"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	caFile = filepath.Join(t.TempDir(), "forge.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	return strings.TrimPrefix(server.URL, "https://") + "/owner/repo", bare, caFile
}

// runForge runs request with token as the job's forge token, trusting the
// test server's certificate. It returns what the steps wrote, read from the
// run's event log.
func runForge(t *testing.T, request runnerv1.RunRequest, token, caFile string) (RunResult, string) {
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
		if event.Type == "process.output" {
			data, err := base64.StdEncoding.DecodeString(event.Data)
			if err != nil {
				t.Fatal(err)
			}
			output.Write(data)
		}
		output.WriteString(event.Message)
	}
	return result, output.String()
}

func forgeRequest(repository string, steps ...runnerv1.Step) runnerv1.RunRequest {
	request := stepsRequest(steps...)
	request.Repository = repository
	request.Vars = map[string]string{"repo": repository}
	request.ForgeKind = forge.KindForgejo
	return request
}

// gateOnPrivateRepository pauses a run at a gate after one commit on a
// clone of the private repository, then force-pushes its base branch so the
// checkpoint's pinned base is on no branch. It returns the checkpoint.
func gateOnPrivateRepository(t *testing.T, repository, bare, caFile string) *runnerv1.Checkpoint {
	t.Helper()
	checkout := `git clone --quiet 'https://` + repository + `.git' . && git switch -c "$JIDOKA_BRANCH"`
	request := forgeRequest(repository,
		runnerv1.Step{Name: "checkout", Run: checkout},
		runnerv1.Step{Name: "spec", Run: `printf 'agent spec version\n' > README.md && git commit -qam "Agent modifies README"`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?"}},
		runnerv1.Step{Name: "implement", Run: `true`},
	)
	result, _ := runForge(t, request, forgeFetchToken, caFile)
	if result.State != StateWaiting || result.Checkpoint == nil || result.Checkpoint.BaseSHA == "" {
		t.Fatalf("gate run = %+v", result)
	}
	rewriter := t.TempDir()
	runTestGit(t, rewriter, "clone", "--quiet", bare, ".")
	runTestGit(t, rewriter, "commit", "--quiet", "--amend", "-m", "Rewritten history")
	runTestGit(t, rewriter, "push", "--quiet", "--force", "origin", "main")
	if branches := runTestGit(t, bare, "branch", "--contains", result.Checkpoint.BaseSHA); branches != "" {
		t.Fatalf("pinned base %s is still on %q", result.Checkpoint.BaseSHA, branches)
	}
	return result.Checkpoint
}

// A private repository serves nothing without the job's token, so resuming
// from a shallow clone that lacks the checkpoint's base fetches it with the
// token. A credential helper a step names in .git/config still never runs.
func TestResumeFetchesTheCheckpointBaseFromAPrivateRepositoryWithTheJobsToken(t *testing.T) {
	repository, bare, caFile := privateGitServer(t, forgeFetchToken)
	checkpoint := gateOnPrivateRepository(t, repository, bare, caFile)
	host, _, _ := strings.Cut(repository, "/")
	marker := filepath.Join(t.TempDir(), "helper-ran")
	checkout := `git clone --quiet --depth=1 'https://` + repository + `.git' . && git switch -c "$JIDOKA_BRANCH" &&
! git cat-file -e ` + checkpoint.BaseSHA + `^{commit} 2>/dev/null &&
git config credential.helper '!touch ` + marker + `' &&
git config 'credential.https://` + host + `.helper' '!touch ` + marker + `'`
	request := forgeRequest(repository,
		runnerv1.Step{Name: "checkout", Run: checkout},
		runnerv1.Step{Name: "spec", Run: `exit 99`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?"}},
		runnerv1.Step{Name: "implement", Run: `
test "$(git rev-parse HEAD~1)" = "` + checkpoint.BaseSHA + `"
grep -q "agent spec version" README.md
printf 'Restored the pinned base.\n' > "$JIDOKA_DIR/result.md"
`},
	)
	request.ResumeFromStep = "implement"
	request.Checkpoint = checkpoint

	result, _ := runForge(t, request, forgeFetchToken, caFile)
	if result.State != StateSucceeded || result.Report == nil || result.Report.Summary != "Restored the pinned base." {
		t.Fatalf("resume = %+v", result)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("a credential helper from .git/config ran: %v", err)
	}
}

// With a token the forge refuses, the resume fails on the fetch, says which
// commit it could not fetch, and shows the token nowhere.
func TestResumeWithATokenTheForgeRefusesFailsOnTheFetchAndHidesTheToken(t *testing.T) {
	const wrongToken = "wrong-token-0123456789abcdef"
	repository, bare, caFile := privateGitServer(t, forgeFetchToken)
	checkpoint := gateOnPrivateRepository(t, repository, bare, caFile)
	// The checkout itself uses the good token, so only the runner's fetch
	// meets the one the forge refuses.
	checkout := `JIDOKA_FORGE_TOKEN='` + forgeFetchToken + `' git clone --quiet --depth=1 'https://` + repository + `.git' . && git switch -c "$JIDOKA_BRANCH"`
	request := forgeRequest(repository,
		runnerv1.Step{Name: "checkout", Run: checkout + ` && echo "token $JIDOKA_FORGE_TOKEN"`},
		runnerv1.Step{Name: "spec", Run: `exit 99`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?"}},
		runnerv1.Step{Name: "implement", Run: `exit 98`},
	)
	request.ResumeFromStep = "implement"
	request.Checkpoint = checkpoint

	result, output := runForge(t, request, wrongToken, caFile)
	if result.State != StateFailed || result.FailedStep != "implement" {
		t.Fatalf("resume = %+v", result)
	}
	want := "restore checkpoint: resolve checkpoint base commit " + checkpoint.BaseSHA + ": fetch base commit " + checkpoint.BaseSHA + " from origin: "
	// The runner's git sent the token and the forge refused it, rather than
	// sending none.
	if !strings.HasPrefix(result.Error, want) || !strings.Contains(result.Error, "Authentication failed") {
		t.Fatalf("error = %q, want it to start with %q and say the forge refused the token", result.Error, want)
	}
	if !strings.Contains(output, "token ***") {
		t.Fatalf("output = %q, want the step's masked token", output)
	}
	for _, text := range []string{result.Error, output} {
		if strings.Contains(text, wrongToken) {
			t.Errorf("the token shows in %q", text)
		}
	}
}
