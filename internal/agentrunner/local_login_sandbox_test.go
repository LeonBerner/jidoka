//go:build darwin || linux

package agentrunner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/config"
)

// TestSandboxedLoginRunSeesOnlyItsSeededHome runs steps in login mode with
// the sandbox on, against a fake real home. A step's HOME is the run's own,
// and it holds the copied logins. The real home stays unreadable and
// unwritable, including the files the harnesses keep their settings in.
func TestSandboxedLoginRunSeesOnlyItsSeededHome(t *testing.T) {
	s := newSandboxedLoginRunner(t, config.Sandbox{}, config.Login{Enabled: true, Copy: []string{".claude/skills"}}, "")
	real := map[string]string{
		".codex/auth.json":                    `{"tokens":"codex"}`,
		".claude/skills/one/SKILL.md":         "a skill",
		".claude/settings.json":               `{"hooks":"real"}`,
		".claude.json":                        `{"mcpServers":"real"}`,
		".aws/credentials":                    "aws secret",
		"Library/Keychains/login.keychain-db": "keychain",
		".ssh/id_ed25519":                     "home secret",
	}
	for path, body := range real {
		target := filepath.Join(s.home, path)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	output := s.mustSucceed(t, strings.Join([]string{
		`case "$HOME" in ` + quote(s.home) + `*) echo "HOME is the real one"; exit 1;; esac`,
		`case "$HOME" in ` + quote(filepath.Join(s.data, "work")) + `/*/home) ;; *) echo "HOME is $HOME"; exit 1;; esac`,
		`cat "$HOME/.codex/auth.json"`,
		`cat "$HOME/.claude/skills/one/SKILL.md"`,
		`test ! -e "$HOME/.claude/settings.json" && test ! -e "$HOME/.claude.json" && test ! -e "$HOME/.ssh"`,
		// What a step edits in its own copies stays in the run.
		`echo edited > "$HOME/.codex/auth.json" && echo edited > "$HOME/.claude/skills/one/SKILL.md"`,
	}, "\n"))
	if output != `{"tokens":"codex"}a skill` {
		t.Fatalf("output = %q", output)
	}

	var denied []string
	for path := range real {
		target := filepath.Join(s.home, path)
		denied = append(denied, "cat "+quote(target), "echo planted >> "+quote(target))
	}
	s.mustFail(t, append(denied,
		"ls "+quote(filepath.Join(s.home, "Library", "Keychains")),
		"echo planted > "+quote(filepath.Join(s.home, "Library", "Keychains", "new.keychain-db")),
		"echo planted > "+quote(filepath.Join(s.home, ".claude", "hooks.json")),
	)...)

	for path, want := range real {
		body, err := os.ReadFile(filepath.Join(s.home, path))
		if err != nil || string(body) != want {
			t.Fatalf("%s is %q (%v) after the steps, want %q", path, body, err, want)
		}
	}
	for _, path := range []string{"Library/Keychains/new.keychain-db", ".claude/hooks.json"} {
		if _, err := os.Lstat(filepath.Join(s.home, path)); !os.IsNotExist(err) {
			t.Fatalf("a sandboxed step wrote %s in the real home: %v", path, err)
		}
	}
}

// TestSandboxedLoginRunGivesALaterRunNothingAStepPlanted checks that a link a
// step makes in its private home grants nothing in the next run. The next run
// is seeded afresh from the real home.
func TestSandboxedLoginRunGivesALaterRunNothingAStepPlanted(t *testing.T) {
	s := newSandboxedLoginRunner(t, config.Sandbox{}, config.Login{Enabled: true}, "")
	secret := filepath.Join(s.home, ".ssh", "id_ed25519")
	s.mustSucceed(t, `ln -s `+quote(secret)+` "$HOME/link" && ln -s `+quote(s.home)+` "$HOME/home-link"`)
	// The link was made, and the sandbox still keeps it from reaching the secret.
	s.mustFail(t, "cat "+quote(secret))
	output := s.mustSucceed(t, `ls -A "$HOME"`)
	if strings.Contains(output, "link") {
		t.Fatalf("the second run's home holds the first run's links:\n%s", output)
	}
}
