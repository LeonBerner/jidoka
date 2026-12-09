package cli

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/identity"
)

func TestInviteCLICreateListRevoke(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	cfgYAML := "server:\n  public_url: https://jidoka.example.com\ngithub:\n  handle: jidoka-bot\n"
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	// GitHub answers with the login's own case.
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.URL.Path, "/users/alice") {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"id": 7, "login": "alice"}`))
	}))
	t.Cleanup(github.Close)
	githubAPI = github.URL
	t.Cleanup(func() { githubAPI = identity.GitHubAPI })

	runCLI := func(args ...string) (string, string, int) {
		var stdout, stderr bytes.Buffer
		full := append([]string{"--config", cfgPath}, args...)
		code := Execute(t.Context(), full, strings.NewReader(""), &stdout, &stderr, "v1")
		return stdout.String(), stderr.String(), code
	}

	out, errOut, code := runCLI("invite", "create", "--role", "member", "--github", "Alice")
	if code != 0 || !strings.HasPrefix(strings.TrimSpace(out), "https://jidoka.example.com/#/invite#minv_") {
		t.Fatalf("invite create code=%d out=%q err=%q", code, out, errOut)
	}
	if _, errOut, code := runCLI("invite", "create", "--github", "nobody"); code == 0 || !strings.Contains(errOut, "GitHub has no account") {
		t.Fatalf("an invite for a login GitHub does not know: code=%d err=%q", code, errOut)
	}

	out, errOut, code = runCLI("invite", "list")
	if code != 0 || !strings.Contains(out, "github:alice") || !strings.Contains(out, "member") {
		t.Fatalf("invite list code=%d out=%q err=%q", code, out, errOut)
	}

	// Extract invite ID from the second line of tabwriter output.
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 {
		t.Fatalf("unexpected list output: %q", out)
	}
	invID := strings.Fields(lines[1])[0]

	out, errOut, code = runCLI("invite", "revoke", invID)
	if code != 0 || !strings.Contains(out, "revoked "+invID) {
		t.Fatalf("invite revoke code=%d out=%q err=%q", code, out, errOut)
	}

	out, _, code = runCLI("invite", "list")
	if code != 0 || strings.Contains(out, invID) {
		t.Fatalf("revoked invite still listed: %q", out)
	}
}
