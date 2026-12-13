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
)

// serveGitOverHTTPS serves bare as owner/repo.git over HTTPS with git
// http-backend, to a client that sends basic auth x-access-token:token. It
// returns the repository as a run names it and a file with the server's
// certificate for GIT_SSL_CAINFO.
func serveGitOverHTTPS(t *testing.T, bare, token string) (repository, caFile string) {
	t.Helper()
	runTestGit(t, bare, "config", "uploadpack.allowAnySHA1InWant", "true")
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "owner"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(bare, filepath.Join(root, "owner", "repo.git")); err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{
		Path: filepath.Join(strings.TrimSpace(runTestGit(t, root, "--exec-path")), "git-http-backend"),
		Env:  []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "HOME=" + t.TempDir()},
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, password, ok := r.BasicAuth(); !ok || user != "x-access-token" || password != token {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	caFile = filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	return strings.TrimPrefix(server.URL, "https://") + "/owner/repo", caFile
}

// forgeRequest is a run on repository, a Forgejo repository the test serves.
func forgeRequest(repository string, steps ...runnerv1.Step) runnerv1.RunRequest {
	request := stepsRequest(steps...)
	request.Repository = repository
	request.ForgeKind = "forgejo"
	request.Vars = map[string]string{"repo": repository}
	return request
}

// runWithForgeToken runs request with token as the forge token, trusting the
// test server's certificate. It returns the run's result and its event log.
func runWithForgeToken(t *testing.T, request runnerv1.RunRequest, token, caFile string) (RunResult, string) {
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
	return result, filepath.Join(dataDirectory, "runs", request.RunID, "events.jsonl")
}

// pauseThenOrphanBase pauses a run at a gate after a commit on top of the
// served repository's main, then force-pushes main so the checkpoint's pinned
// base is on no branch. It returns the checkpoint and its base.
func pauseThenOrphanBase(t *testing.T, bare, repository, token, caFile string) (*runnerv1.Checkpoint, string) {
	t.Helper()
	probe := t.TempDir()
	runTestGit(t, probe, "clone", "--quiet", bare, ".")
	base := runTestGit(t, probe, "rev-parse", "HEAD")

	res, _ := runWithForgeToken(t, forgeRequest(repository,
		runnerv1.Step{Name: "checkout", Run: `git clone --quiet 'https://` + repository + `.git' . && git switch -c "$JIDOKA_BRANCH"`},
		runnerv1.Step{Name: "spec", Run: `
printf 'agent spec version\n' > README.md
git add README.md
git commit -qm "Agent modifies README"
printf 'Spec details\n' > "$JIDOKA_DIR/spec.md"
`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "spec.md"}},
		runnerv1.Step{Name: "implement", Run: `true`},
	), token, caFile)
	if res.State != StateWaiting || res.Checkpoint == nil || res.Checkpoint.BaseSHA != base {
		t.Fatalf("pause = %+v, want a checkpoint on %s", res, base)
	}

	runTestGit(t, probe, "switch", "--quiet", "--orphan", "rewritten")
	if err := os.WriteFile(filepath.Join(probe, "README.md"), []byte("rewritten history\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, probe, "add", "README.md")
	runTestGit(t, probe, "commit", "-qm", "Rewrite main")
	runTestGit(t, probe, "push", "--quiet", "--force", "origin", "rewritten:main")
	if refs := runTestGit(t, bare, "for-each-ref", "--contains", base); refs != "" {
		t.Fatalf("base %s is still on %s", base, refs)
	}
	return res.Checkpoint, base
}

func TestResumeFetchesAnOrphanedBaseWithTheForgeToken(t *testing.T) {
	const token = "forge-token-0123456789abcdef"
	bare := initBareRemote(t)
	repository, caFile := serveGitOverHTTPS(t, bare, token)
	checkpoint, base := pauseThenOrphanBase(t, bare, repository, token, caFile)

	// The step names helpers of its own, which the runner's git must not
	// start even while it sends the forge's.
	marker := filepath.Join(t.TempDir(), "marker")
	trap := filepath.Join(t.TempDir(), "trap.sh")
	if err := os.WriteFile(trap, []byte("#!/bin/sh\necho \"$*\" >> '"+marker+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	host, _, _ := strings.Cut(repository, "/")
	request := forgeRequest(repository,
		runnerv1.Step{Name: "checkout", Run: `
git clone --quiet --depth=1 'https://` + repository + `.git' . && git switch -c "$JIDOKA_BRANCH" &&
git config credential.helper '!` + trap + ` plain' &&
git config 'credential.https://` + host + `.helper' '!` + trap + ` host' &&
git config 'credential.https://` + repository + `.git.helper' '!` + trap + ` path'
`},
		runnerv1.Step{Name: "spec", Run: `exit 99`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "spec.md"}},
		runnerv1.Step{Name: "implement", Run: `
test "$(git rev-parse HEAD~1)" = "` + base + `"
grep -q "agent spec version" README.md
printf 'Restored the orphaned base.\n' > "$JIDOKA_DIR/result.md"
`},
	)
	request.ResumeFromStep = "implement"
	request.Checkpoint = checkpoint

	res, _ := runWithForgeToken(t, request, token, caFile)
	if res.State != StateSucceeded || res.Report == nil || res.Report.Summary != "Restored the orphaned base." {
		t.Fatalf("resume = %+v", res)
	}
	if got := readMarker(t, marker); got != "" {
		t.Fatalf("the runner's git ran helpers the step configured:\n%s", got)
	}
}

func TestResumeWithAWrongTokenSaysWhichBaseItCouldNotFetch(t *testing.T) {
	const token = "forge-token-0123456789abcdef"
	const wrong = "wrong-token-fedcba9876543210"
	bare := initBareRemote(t)
	repository, caFile := serveGitOverHTTPS(t, bare, token)
	checkpoint, base := pauseThenOrphanBase(t, bare, repository, token, caFile)

	// The wrong token cannot clone, so the checkout clones the files and
	// then points origin at the served repository.
	request := forgeRequest(repository,
		runnerv1.Step{Name: "checkout", Run: `git clone --quiet --depth=1 'file://` + bare + `' . && git remote set-url origin 'https://` + repository + `.git' && git switch -c "$JIDOKA_BRANCH"`},
		runnerv1.Step{Name: "spec", Run: `exit 99`},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Approve?", Details: "spec.md"}},
		runnerv1.Step{Name: "implement", Run: `echo "must not run" >&2; exit 99`},
	)
	request.ResumeFromStep = "implement"
	request.Checkpoint = checkpoint

	res, events := runWithForgeToken(t, request, wrong, caFile)
	if res.State != StateFailed || !strings.Contains(res.Error, "fetch base commit "+base) {
		t.Fatalf("resume = %+v, want a failure to fetch %s", res, base)
	}
	var output strings.Builder
	for _, event := range readEvents(t, events) {
		data, err := base64.StdEncoding.DecodeString(event.Data)
		if err != nil {
			data = []byte(event.Data)
		}
		output.Write(data)
		output.WriteString(event.Message)
	}
	for _, secret := range []string{wrong, token} {
		if strings.Contains(res.Error, secret) || strings.Contains(output.String(), secret) || (res.Report != nil && strings.Contains(res.Report.Summary, secret)) {
			t.Errorf("%q shows in the error %q, the report %+v or the output %q", secret, res.Error, res.Report, output.String())
		}
	}
}
