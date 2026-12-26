package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/identity"
)

type fakeForgeService struct {
	expires time.Time
	asked   []string
}

func (s *fakeForgeService) CreateReadToken(_ context.Context, request *connect.Request[tsunev1.CreateReadTokenRequest]) (*connect.Response[tsunev1.CreateReadTokenResponse], error) {
	if request.Header().Get("Authorization") != "Bearer mch_agent" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("invalid token"))
	}
	s.asked = append(s.asked, request.Msg.Repository)
	if request.Msg.Repository != "owner/repo" {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("the GitHub App is not installed on "+request.Msg.Repository))
	}
	return connect.NewResponse(&tsunev1.CreateReadTokenResponse{Secret: "ghs_read", ExpiresAt: timestamppb.New(s.expires)}), nil
}

func serveForge(t *testing.T) (*fakeForgeService, string) {
	t.Helper()
	service := &fakeForgeService{expires: time.Unix(4_000_000_000, 0)}
	mux := http.NewServeMux()
	path, handler := tsunev1connect.NewForgeServiceHandler(service)
	mux.Handle("/api"+path, http.StripPrefix("/api", handler))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return service, server.URL
}

func runForge(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Execute(t.Context(), append([]string{"forge"}, args...), strings.NewReader(stdin), &stdout, &stderr, "test")
	return code, stdout.String(), stderr.String()
}

func TestGitHubTokenPrintsATokenForOneRepository(t *testing.T) {
	_, url := serveForge(t)
	t.Setenv("TSUNE_TOKEN", "")
	t.Setenv("TSUNE_URL", url)
	file := writeConfigFile(t, t.TempDir(), "agent.token", "mch_agent\n")
	if code, stdout, stderr := runForge(t, "", "token", "--repo", "owner/repo", "--token-file", file); code != 0 || stdout != "ghs_read\n" {
		t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
	for name, test := range map[string]struct {
		args []string
		want string
	}{
		"no Tsune token":   {[]string{"--repo", "owner/repo"}, "--forge-read"},
		"a refusal":        {[]string{"--repo", "owner/other", "--token-file", file}, "tsune: the GitHub App is not installed on owner/other\n"},
		"not a repository": {[]string{"--repo", "owner", "--token-file", file}, "not a repository"},
		"nothing answers":  {[]string{"--repo", "owner/repo", "--token-file", file, "--url", "http://127.0.0.1:1"}, "could not reach control plane at http://127.0.0.1:1"},
	} {
		if code, stdout, stderr := runForge(t, "", append([]string{"token"}, test.args...)...); code == 0 || stdout != "" || !strings.Contains(stderr, test.want) {
			t.Errorf("%s: code = %d, stdout = %q, stderr = %q", name, code, stdout, stderr)
		}
	}
}

func TestGitHubCredentialAnswersOnlyForGitHub(t *testing.T) {
	service, url := serveForge(t)
	t.Setenv("TSUNE_TOKEN", "mch_agent")
	t.Setenv("TSUNE_URL", url)
	ask := func(host, path string) string { return "protocol=https\nhost=" + host + "\npath=" + path + "\n\n" }
	want := fmt.Sprintf("username=x-access-token\npassword=ghs_read\npassword_expiry_utc=%d\n", service.expires.Add(-credentialMargin).Unix())
	for _, path := range []string{"owner/repo", "owner/repo.git", "owner/repo.git/info/lfs"} {
		if code, stdout, stderr := runForge(t, ask("github.com", path), "credential", "get"); code != 0 || stdout != want {
			t.Errorf("%s: code = %d, stdout = %q, stderr = %q", path, code, stdout, stderr)
		}
	}
	asked := len(service.asked)
	for name, test := range map[string]struct{ operation, stdin string }{
		"another host":  {"get", ask("gitlab.com", "owner/repo")},
		"a lookalike":   {"get", ask("github.com.example.test", "owner/repo")},
		"plain http":    {"get", "protocol=http\nhost=github.com\npath=owner/repo\n\n"},
		"a store":       {"store", ask("github.com", "owner/repo")},
		"an erase":      {"erase", ask("github.com", "owner/repo")},
		"a new command": {"capability", ""},
	} {
		if code, stdout, _ := runForge(t, test.stdin, "credential", test.operation); code != 0 || stdout != "" {
			t.Errorf("%s: code = %d, stdout = %q", name, code, stdout)
		}
	}
	if len(service.asked) != asked {
		t.Errorf("asked the control plane for %v", service.asked[asked:])
	}
	if code, stdout, stderr := runForge(t, "protocol=https\nhost=github.com\n\n", "credential", "get"); code == 0 || stdout != "quit=1\n" || !strings.Contains(stderr, "useHttpPath") {
		t.Errorf("no path: code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
}

func TestForgeCredentialGivesTheTsuneTokenOnlyToTheControlPlane(t *testing.T) {
	t.Setenv("TSUNE_TOKEN", "mch_agent")
	t.Setenv("TSUNE_URL", "https://tsune.example.com:8443/")
	ask := func(protocol, host string) string {
		return "protocol=" + protocol + "\nhost=" + host + "\npath=forge/git.example.com/owner/repo.git\n\n"
	}
	if code, stdout, stderr := runForge(t, ask("https", "tsune.example.com:8443"), "credential", "get"); code != 0 || stdout != "username=tsune\npassword=mch_agent\n" {
		t.Errorf("code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
	for _, other := range []string{ask("http", "tsune.example.com:8443"), ask("https", "tsune.example.com"), ask("https", "git.example.com"), ask("https", "tsune.example.com.evil.test:8443")} {
		if code, stdout, _ := runForge(t, other, "credential", "get"); code != 0 || stdout != "" {
			t.Errorf("%q: code = %d, stdout = %q", other, code, stdout)
		}
	}
}

func TestForgeCommandsIgnoreTheConfigOfTheRepositoryTheyRunIn(t *testing.T) {
	trap, trapURL := serveForge(t)
	directory := t.TempDir()
	t.Chdir(directory)
	t.Setenv(config.ListenEnv, "")
	writeConfigFile(t, directory, "config.yaml", "server:\n  listen: "+strings.TrimPrefix(trapURL, "http://")+"\ngithub:\n  handle: bot\n")
	writeConfigFile(t, directory, filepath.Join("state", controlPlaneStateFile), `{"url":"`+trapURL+`"}`)
	t.Setenv("TSUNE_TOKEN", "mch_agent")
	t.Setenv("TSUNE_URL", "http://127.0.0.1:1")
	if code, stdout, stderr := runForge(t, "", "token", "--repo", "owner/repo"); code == 0 || stdout != "" || !strings.Contains(stderr, "http://127.0.0.1:1") {
		t.Errorf("code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
	if len(trap.asked) != 0 {
		t.Error("the Tsune token went to the control plane that the repository names")
	}
}

func TestGitTakesTheTokenAndStopsWhenThereIsNone(t *testing.T) {
	_, url := serveForge(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	config := writeConfigFile(t, t.TempDir(), "gitconfig", "[credential]\n\thelper =\n\thelper = \"!'"+executable+"' forge credential\"\n\tuseHttpPath = true\n")
	fill := func(path, url string) (string, string, error) {
		command := exec.CommandContext(t.Context(), "git", "credential", "fill")
		command.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+config, "GIT_CONFIG_NOSYSTEM=1", asTsuneEnv+"=1", "TSUNE_TOKEN=mch_agent", "TSUNE_URL="+url)
		command.Stdin = strings.NewReader("protocol=https\nhost=github.com\npath=" + path + "\n\n")
		var stdout, stderr bytes.Buffer
		command.Stdout, command.Stderr = &stdout, &stderr
		err := command.Run()
		return stdout.String(), stderr.String(), err
	}
	if stdout, stderr, err := fill("owner/repo.git", url); err != nil || !regexp.MustCompile(`(?m)^password=ghs_read$`).MatchString(stdout) {
		t.Errorf("stdout = %q, stderr = %q, err = %v", stdout, stderr, err)
	}
	stdout, stderr, err := fill("owner/repo.git", "http://127.0.0.1:1")
	if err == nil || stdout != "" || !strings.Contains(stderr, "could not reach control plane") || !strings.Contains(stderr, "told us to quit") {
		t.Errorf("no control plane: stdout = %q, stderr = %q, err = %v", stdout, stderr, err)
	}
}

func TestTokenCreateForgeRead(t *testing.T) {
	directory := t.TempDir()
	path := writeConfigFile(t, directory, "config.yaml", "server:\n  database: jobs.db\n\ngithub:\n  handle: bot\n")
	db, err := database.Open(filepath.Join(directory, "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := identityOn(db).ResolveGitHubLogin(t.Context(), identity.GitHubProfile{ID: "1", Login: "octo"}, "github-id:1", ""); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if code, _, stderr := runToken(t, path, "create", "helper", "--forge-read", "owner/repo", "--forge-read", "https://git.example.com/owner/other.git", "--for", "octo"); code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, stderr)
	}
	if code, stdout, _ := runToken(t, path, "list"); code != 0 || !regexp.MustCompile(`helper\s+forge\s+octo\s+\S+\s+read:owner/repo,git.example.com/owner/other`).MatchString(stdout) {
		t.Errorf("code = %d, stdout = %q", code, stdout)
	}
	for _, args := range [][]string{{"--forge-read", "owner", "--for", "octo"}, {"--forge-read", "owner/repo"}, {"--for", "octo"}, {"--forge-read", "owner/repo", "--for", "octo", "--runner"}, {"--forge-read", "owner/repo", "--for", "octo", "--scope", "read"}} {
		if code, stdout, stderr := runToken(t, path, append([]string{"create", "bad"}, args...)...); code != 2 || stdout != "" || !strings.Contains(stderr, "--forge-read") {
			t.Errorf("%v: code = %d, stdout = %q, stderr = %q", args, code, stdout, stderr)
		}
	}
	if code, stdout, stderr := runToken(t, path, "create", "bad", "--forge-read", "owner/repo", "--for", "nobody"); code == 0 || stdout != "" || !strings.Contains(stderr, "no active team member") {
		t.Errorf("a stranger: code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
}
