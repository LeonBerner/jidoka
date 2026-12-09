package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/identity"
)

func TestUserCLILifecycle(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	dbPath := filepath.Join(dir, ".jidoka", "jobs.db")
	cfgYAML := "github:\n  handle: jidoka-bot\n"
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	// Seed 2 users directly via Store.
	db, err := database.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	store := identityOn(db)
	if _, err := store.ResolveGitHubLogin(t.Context(), identity.GitHubProfile{ID: "1", Login: "octo", Name: "Octo", PrimaryEmail: "o@e.com", VerifiedEmails: []string{"o@e.com"}}, "github:octo", ""); err != nil {
		t.Fatal(err)
	}
	invite, _, err := store.CreateInvite(t.Context(), identity.UserRoleMember, identity.GitHubAccount{ID: "2", Login: "alice"}, "", "cli")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ResolveGitHubLogin(t.Context(), identity.GitHubProfile{ID: "2", Login: "alice", Name: "Alice", PrimaryEmail: "a@e.com", VerifiedEmails: []string{"a@e.com"}}, "", invite.ID); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	runCLI := func(args ...string) (string, string, int) {
		var stdout, stderr bytes.Buffer
		full := append([]string{"--config", cfgPath}, args...)
		code := Execute(t.Context(), full, strings.NewReader(""), &stdout, &stderr, "v1")
		return stdout.String(), stderr.String(), code
	}

	out, errOut, code := runCLI("user", "list")
	if code != 0 || !strings.Contains(out, "octo") || !strings.Contains(out, "alice") {
		t.Fatalf("user list code=%d out=%q err=%q", code, out, errOut)
	}

	// Sole admin cannot be disabled via CLI.
	_, errOut, code = runCLI("user", "disable", "octo")
	if code == 0 || !strings.Contains(errOut, "last active admin") {
		t.Fatalf("disable sole admin code=%d err=%q", code, errOut)
	}

	out, errOut, code = runCLI("user", "set-role", "alice", "viewer")
	if code != 0 || !strings.Contains(out, "role to viewer") {
		t.Fatalf("set-role code=%d out=%q err=%q", code, out, errOut)
	}

	out, errOut, code = runCLI("user", "disable", "alice")
	if code != 0 || !strings.Contains(out, "disabled alice") {
		t.Fatalf("disable alice code=%d out=%q err=%q", code, out, errOut)
	}

	out, errOut, code = runCLI("user", "enable", "alice")
	if code != 0 || !strings.Contains(out, "enabled alice") {
		t.Fatalf("enable alice code=%d out=%q err=%q", code, out, errOut)
	}
}
