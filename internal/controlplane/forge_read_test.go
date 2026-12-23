package controlplane

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"github.com/LeonBerner/jidoka/internal/identity"
)

func run(t *testing.T, directory string, args ...string) (string, error) {
	t.Helper()
	command := exec.CommandContext(t.Context(), "git", args...)
	command.Dir = directory
	command.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com")
	output, err := command.CombinedOutput()
	return string(output), err
}

func TestHalfAnAnswerOfForgejoIsAnError(t *testing.T) {
	f, forgejo := newForgejoFixture(t)
	reader := forgejo.AddAccount("bossy")
	token := f.newForgeToken(t, "helper", "forgejo.test/owner/app")
	boss, err := f.identity.FindUserByIDOrLogin(t.Context(), "boss")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.identity.LinkForgeAccount(t.Context(), boss.ID, identity.ForgeAccount{Host: "forgejo.test", ID: strconv.FormatInt(reader, 10), Login: "bossy"}); err != nil {
		t.Fatal(err)
	}
	real := forgejo.Config.Handler
	forgejo.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/pulls") {
			real.ServeHTTP(w, r)
			return
		}
		_, _ = io.WriteString(w, "[half")
		_ = http.NewResponseController(w).Flush()
		panic(http.ErrAbortHandler)
	})
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.http.URL+"/forge/forgejo.test/api/v1/repos/owner/app/pulls", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if body, err := io.ReadAll(response.Body); err == nil || response.StatusCode != http.StatusOK {
		t.Errorf("answer = %d %q, err = %v; want a broken connection", response.StatusCode, body, err)
	}
}

func TestAForgeTokenReadsForgejoThroughTheControlPlane(t *testing.T) {
	f, forgejo := newForgejoFixture(t)
	var audit bytes.Buffer
	f.server.auditLog = newAuditLogger(&audit)
	remote := filepath.Join(t.TempDir(), "app.git")
	work := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "--bare", "-b", "main", remote}, {"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "first"}, {"push", "-q", remote, "main"}} {
		if output, err := run(t, work, args...); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
	}
	reader := forgejo.AddAccount("bossy")
	app := forgejo.AddRepo("owner", "app")
	forgejo.Update(func() { app.Remote, app.Private = remote, true })
	token := f.newForgeToken(t, "helper", "forgejo.test/owner/app", "forgejo.test/owner/other")
	at := func(path string) string {
		return strings.Replace(f.http.URL, "http://", "http://jidoka:"+token+"@", 1) + "/forge/forgejo.test/" + path
	}
	clone := func(path string) (string, string, error) {
		into := filepath.Join(t.TempDir(), "clone")
		output, err := run(t, work, "clone", at(path), into)
		return into, output, err
	}

	if _, output, err := clone("owner/app.git"); err == nil || !strings.Contains(output, "403") {
		t.Fatalf("an owner with no linked account: err = %v, output = %s", err, output)
	}
	boss, err := f.identity.FindUserByIDOrLogin(t.Context(), "boss")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.identity.LinkForgeAccount(t.Context(), boss.ID, identity.ForgeAccount{Host: "forgejo.test", ID: "12345", Login: "gone"}); err != nil {
		t.Fatal(err)
	}
	if _, output, err := clone("owner/app.git"); err == nil || !strings.Contains(output, "403") {
		t.Fatalf("an owner with no access: err = %v, output = %s", err, output)
	}
	forgejo.Update(func() { app.Collaborators = map[int64]string{reader: "read"} })
	if _, err := f.identity.LinkForgeAccount(t.Context(), boss.ID, identity.ForgeAccount{Host: "forgejo.test", ID: strconv.FormatInt(reader, 10), Login: "bossy"}); err != nil {
		t.Fatal(err)
	}
	into, output, err := clone("owner/app.git")
	if err != nil {
		t.Fatalf("clone: %v: %s", err, output)
	}
	if _, err := run(t, into, "commit", "-q", "--allow-empty", "-m", "second"); err != nil {
		t.Fatal(err)
	}
	if output, err := run(t, into, "push", "origin", "main"); err == nil || !strings.Contains(output, "403") {
		t.Fatalf("a push: err = %v, output = %s", err, output)
	}
	if _, output, err := clone("owner/other.git"); err == nil || !strings.Contains(output, "not found") {
		t.Errorf("not a project: err = %v, output = %s", err, output)
	}

	for _, test := range []struct {
		path, token string
		cookie      bool
		want        int
	}{
		{"api/v1/repos/owner/app/pulls", token, false, http.StatusOK},
		{"api/v1/repos/owner/app/hooks", token, false, http.StatusForbidden},
		{"api/v1/repos/owner/app/pulls", f.token, false, http.StatusForbidden},
		{"api/v1/repos/owner/app/pulls", "", false, http.StatusUnauthorized},
		{"api/v1/repos/owner/app/pulls", "", true, http.StatusUnauthorized},
		{"api/v1/user", token, false, http.StatusForbidden},
	} {
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.http.URL+"/forge/forgejo.test/"+test.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if test.token != "" {
			request.Header.Set("Authorization", "Bearer "+test.token)
		}
		if test.cookie {
			request.AddCookie(f.signInCookie(t, f.token))
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if response.StatusCode != test.want || !strings.Contains(response.Header.Get("Content-Security-Policy"), "sandbox") {
			t.Errorf("%+v: %d %s", test, response.StatusCode, body)
		}
	}

	if _, err := f.createReadToken(t, token, "forgejo.test/owner/app"); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "/forge/forgejo.test/owner/app") {
		t.Errorf("a token for Forgejo: err = %v", err)
	}
	log := audit.String()
	if !strings.Contains(log, `"action":"forge.read"`) || strings.Contains(log, "forgejo-token") || strings.Contains(log, token) {
		t.Errorf("audit log:\n%s", log)
	}
}
