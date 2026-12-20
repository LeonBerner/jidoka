package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeCodex puts a codex on a directory of its own. The codex records in its
// home how it was run: its arguments, and what came on its stdin.
func fakeCodex(t *testing.T, exit string) string {
	t.Helper()
	bin := t.TempDir()
	script := "#!/bin/sh\n" +
		`dir="${CODEX_HOME:-$HOME/.codex}"; mkdir -p "$dir"` + "\n" +
		`printf '%s' "$*" > "$dir/login-args"; cat > "$dir/login-stdin"` + "\n" +
		"exit " + exit + "\n"
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin
}

func prepareWithCodex(t *testing.T, bin string, environment ...string) (WorkspaceOptions, error) {
	t.Helper()
	root := t.TempDir()
	options := WorkspaceOptions{Request: stepsRequest(), Root: root, GitHubToken: "token", Environment: append([]string{"PATH=" + bin + ":/usr/bin:/bin"}, environment...), Home: filepath.Join(root, "home")}
	_, err := PrepareWorkspace(options)
	return options, err
}

func TestACodexStepIsLoggedInWithTheRunnersOpenAIKey(t *testing.T) {
	options, err := prepareWithCodex(t, fakeCodex(t, "0"), "OPENAI_API_KEY=sk-test-key")
	if err != nil {
		t.Fatal(err)
	}
	codex := filepath.Join(options.Home, ".codex")
	args, err := os.ReadFile(filepath.Join(codex, "login-args"))
	if err != nil || string(args) != "login --with-api-key" {
		t.Fatalf("codex ran with %q, err = %v; want a login with the key on stdin", args, err)
	}
	stdin, err := os.ReadFile(filepath.Join(codex, "login-stdin"))
	if err != nil || strings.TrimSpace(string(stdin)) != "sk-test-key" {
		t.Fatalf("codex read %q on stdin, err = %v", stdin, err)
	}
}

func TestTheCodexLoginGoesWhereCodexHomeSays(t *testing.T) {
	codexHome := filepath.Join(t.TempDir(), "codex")
	if _, err := prepareWithCodex(t, fakeCodex(t, "0"), "OPENAI_API_KEY=sk-test-key", "CODEX_HOME="+codexHome); err != nil {
		t.Fatal(err)
	}
	if stdin, err := os.ReadFile(filepath.Join(codexHome, "login-stdin")); err != nil || strings.TrimSpace(string(stdin)) != "sk-test-key" {
		t.Fatalf("codex read %q on stdin, err = %v", stdin, err)
	}
}

func TestAFailedCodexLoginFailsTheRunAndHidesTheKey(t *testing.T) {
	_, err := prepareWithCodex(t, fakeCodex(t, "1"), "OPENAI_API_KEY=sk-test-key")
	if err == nil || !strings.Contains(err.Error(), "codex login") || strings.Contains(err.Error(), "sk-test-key") {
		t.Fatalf("err = %v, want a codex login error without the key", err)
	}
}

func TestNoCodexLoginWithoutAKeyOrACodex(t *testing.T) {
	options, err := prepareWithCodex(t, fakeCodex(t, "0"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(options.Home, ".codex")); !os.IsNotExist(err) {
		t.Fatalf("codex ran without a key: %v", err)
	}
	if _, err := prepareWithCodex(t, t.TempDir(), "OPENAI_API_KEY=sk-test-key"); err != nil {
		t.Fatalf("a runner without codex failed: %v", err)
	}
}
