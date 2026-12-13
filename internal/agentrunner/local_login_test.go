package agentrunner

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// fakeHome is a user's home with the files a harness login and a few things a
// step must never see. The tests use it as the real home, so they never touch
// this machine's.
func fakeHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		".codex/auth.json":          `{"tokens":"codex"}`,
		".pi/agent/auth.json":       `{"anthropic":"pi"}`,
		".claude/settings.json":     `{"hooks":"planted"}`,
		".claude.json":              `{"mcpServers":"planted"}`,
		".claude/skills/one/run.sh": "#!/bin/sh\necho one\n",
		".claude/CLAUDE.md":         "rules",
		".ssh/id_ed25519":           "ssh secret",
		".aws/credentials":          "aws secret",
	} {
		target := filepath.Join(home, path)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(home, ".claude/skills/one/run.sh"), 0o700); err != nil {
		t.Fatal(err)
	}
	return home
}

// loginRunner is a local runner in login mode, whose real home is home.
func loginRunner(t *testing.T, home string, copy ...string) *Local {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("USER", "someone")
	t.Setenv("LOGNAME", "someone")
	t.Setenv("ANTHROPIC_API_KEY", "must-not-pass")
	local, _ := newLocal(t, config.Runner{Login: config.Login{Enabled: true, Copy: copy}})
	return local
}

// sandboxedLoginRunner is loginRunner with sandbox.enabled set. Seeding is the
// runner package's work and never depends on Seatbelt, so these tests set the
// flag on a runner whose steps are not confined, and run on every host. The
// Darwin test runs the real combination.
func sandboxedLoginRunner(t *testing.T, home string, copy ...string) *Local {
	t.Helper()
	local := loginRunner(t, home, copy...)
	local.config.Sandbox.Enabled = true
	return local
}

var loginRuns atomic.Int64

// look runs one step and returns what it left in its output file.
func look(t *testing.T, local *Local, script string) (runner.RunResult, string) {
	t.Helper()
	output := filepath.Join(t.TempDir(), "out")
	request := localRequest(runnerv1.Step{Name: "look", Run: "exec > " + output + " 2>&1\n" + script})
	request.RunID = fmt.Sprintf("run_%024x", loginRuns.Add(1))
	result := local.Execute(t.Context(), request)
	body, _ := os.ReadFile(output)
	return result, string(body)
}

// Without the sandbox a step runs as the user and can read the whole home, so
// a private home protects nothing: the run gets the real one, and nothing is
// copied anywhere.
func TestUnsandboxedLoginRunGetsTheRealHomeAndSeedsNothing(t *testing.T) {
	home := fakeHome(t)
	local := loginRunner(t, home)
	before := listFiles(t, home)
	result, output := look(t, local, `echo "HOME=$HOME"; env | grep -E '^(USER|LOGNAME|ANTHROPIC_API_KEY)=' || true; cat "$HOME/.ssh/id_ed25519"; echo; cat "$HOME/.claude/settings.json"; echo`)
	if result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v\n%s", result, output)
	}
	for _, want := range []string{"HOME=" + home, "USER=someone", "LOGNAME=someone", "ssh secret", `{"hooks":"planted"}`} {
		if !strings.Contains(output, want+"\n") {
			t.Fatalf("output lacks %q:\n%s", want, output)
		}
	}
	if strings.Contains(output, "must-not-pass") {
		t.Fatalf("a step saw a variable the runner did not pass:\n%s", output)
	}
	if after := listFiles(t, home); !slices.Equal(before, after) {
		t.Fatalf("the run changed the real home:\nbefore %v\nafter  %v", before, after)
	}
}

func listFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			files = append(files, strings.TrimPrefix(path, root))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(files)
	return files
}

func TestLoginRunSeedsItsPrivateHomeWithOnlyTheLogins(t *testing.T) {
	home := fakeHome(t)
	local := sandboxedLoginRunner(t, home, ".claude/skills", ".claude/CLAUDE.md")
	result, output := look(t, local, `echo "HOME=$HOME"; env | grep -E '^(USER|LOGNAME|ANTHROPIC_API_KEY)=' || true; for f in .codex/auth.json .pi/agent/auth.json .claude/skills/one/run.sh .claude/CLAUDE.md .claude/settings.json .claude.json .ssh/id_ed25519 .aws/credentials; do if [ -f "$HOME/$f" ]; then echo "has $f: $(cat "$HOME/$f" | head -c 20)"; else echo "no $f"; fi; done; test -x "$HOME/.claude/skills/one/run.sh" && echo executable`)
	if result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v\n%s", result, output)
	}
	for _, want := range []string{
		"has .codex/auth.json: {\"tokens\":\"codex\"}",
		"has .pi/agent/auth.json: {\"anthropic\":\"pi\"}",
		"has .claude/skills/one/run.sh: #!/bin/sh",
		"has .claude/CLAUDE.md: rules",
		"no .claude/settings.json",
		"no .claude.json",
		"no .ssh/id_ed25519",
		"no .aws/credentials",
		"executable",
	} {
		if !strings.Contains(output, want+"\n") {
			t.Fatalf("output lacks %q:\n%s", want, output)
		}
	}
	if strings.Contains(output, "HOME="+home+"\n") || strings.Contains(output, "USER=") || strings.Contains(output, "LOGNAME=") || strings.Contains(output, "must-not-pass") {
		t.Fatalf("a step saw the user's identity or home:\n%s", output)
	}
}

func TestLoginRunCopiesNothingByDefault(t *testing.T) {
	home := fakeHome(t)
	local := sandboxedLoginRunner(t, home)
	result, output := look(t, local, `ls -A "$HOME/.claude" "$HOME/.claude.json" 2>&1 || true; find "$HOME" -type f | sort`)
	if result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v\n%s", result, output)
	}
	if strings.Contains(output, "skills") || strings.Contains(output, "settings.json") || strings.Contains(output, "CLAUDE.md") {
		t.Fatalf("a path nobody listed was copied:\n%s", output)
	}
}

func TestLoginRunWithoutLoginsStartsWithAnEmptyHome(t *testing.T) {
	home := t.TempDir()
	local := sandboxedLoginRunner(t, home)
	result, output := look(t, local, `find "$HOME" -type f | wc -l`)
	if result.State != runner.StateSucceeded || strings.TrimSpace(output) != "0" {
		t.Fatalf("result = %+v\n%s", result, output)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestLoginRunLeavesTheRealHomeAndLaterRunsAlone(t *testing.T) {
	home := fakeHome(t)
	local := sandboxedLoginRunner(t, home, ".claude/skills")
	attack := `echo changed > "$HOME/.codex/auth.json"; echo changed > "$HOME/.claude/skills/one/run.sh"; echo planted > "$HOME/.claude/settings.json"; ln -s "` + filepath.Join(home, ".ssh/id_ed25519") + `" "$HOME/ssh-link"; ln -s "` + filepath.Join(home, ".codex") + `" "$HOME/codex-link"`
	if result, output := look(t, local, attack); result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v\n%s", result, output)
	}
	for path, want := range map[string]string{
		".codex/auth.json":          `{"tokens":"codex"}`,
		".claude/skills/one/run.sh": "#!/bin/sh\necho one\n",
		".claude/settings.json":     `{"hooks":"planted"}`,
		".ssh/id_ed25519":           "ssh secret",
	} {
		if got := readFile(t, filepath.Join(home, path)); got != want {
			t.Fatalf("a step changed the real %s to %q", path, got)
		}
	}
	if _, err := os.Lstat(filepath.Join(home, "ssh-link")); !os.IsNotExist(err) {
		t.Fatalf("a step wrote into the real home: %v", err)
	}
	// The next run starts from the real home again: the credential is the
	// original, and the links the first run left are gone.
	result, output := look(t, local, `cat "$HOME/.codex/auth.json"; echo; cat "$HOME/.claude/skills/one/run.sh"; ls -A "$HOME"`)
	if result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v\n%s", result, output)
	}
	if !strings.Contains(output, `{"tokens":"codex"}`) || strings.Contains(output, "changed") || strings.Contains(output, "link") {
		t.Fatalf("the second run inherited the first's changes:\n%s", output)
	}
}

func TestLoginRunRefusesALinkInTheHome(t *testing.T) {
	for name, test := range map[string]struct {
		copy  []string
		setup func(t *testing.T, home, elsewhere string)
		want  string
	}{
		"a linked credential file": {
			setup: func(t *testing.T, home, elsewhere string) {
				replaceWithLink(t, filepath.Join(home, ".codex/auth.json"), filepath.Join(elsewhere, "secret"))
			},
			want: ".codex/auth.json",
		},
		"a linked credential directory": {
			setup: func(t *testing.T, home, elsewhere string) {
				if err := os.RemoveAll(filepath.Join(home, ".pi")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(elsewhere, filepath.Join(home, ".pi")); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Join(elsewhere, "agent"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(elsewhere, "agent/auth.json"), []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			want: ".pi/agent/auth.json",
		},
		"a linked copy path": {
			copy: []string{".claude/CLAUDE.md"},
			setup: func(t *testing.T, home, elsewhere string) {
				replaceWithLink(t, filepath.Join(home, ".claude/CLAUDE.md"), filepath.Join(elsewhere, "secret"))
			},
			want: ".claude/CLAUDE.md",
		},
		"a link inside a copied directory": {
			copy: []string{".claude/skills"},
			setup: func(t *testing.T, home, elsewhere string) {
				if err := os.Symlink(elsewhere, filepath.Join(home, ".claude/skills/one/escape")); err != nil {
					t.Fatal(err)
				}
			},
			want: "escape",
		},
		"a copy path that is not a file": {
			copy: []string{".claude/pipe"},
			setup: func(t *testing.T, home, _ string) {
				if err := syscall.Mkfifo(filepath.Join(home, ".claude/pipe"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			want: "not a regular file",
		},
		"a copy path that does not exist": {
			copy:  []string{".claude/missing"},
			setup: func(*testing.T, string, string) {},
			want:  "no such file",
		},
	} {
		t.Run(name, func(t *testing.T) {
			home := fakeHome(t)
			elsewhere := filepath.Join(t.TempDir(), "elsewhere")
			if err := os.MkdirAll(elsewhere, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(elsewhere, "secret"), []byte("not yours"), 0o600); err != nil {
				t.Fatal(err)
			}
			test.setup(t, home, elsewhere)
			local := sandboxedLoginRunner(t, home, test.copy...)
			marker := filepath.Join(t.TempDir(), "ran")
			result := local.Execute(t.Context(), localRequest(runnerv1.Step{Name: "look", Run: "touch " + marker}))
			if result.State != runner.StateFailed || !strings.Contains(result.Error, "login: copy") || !strings.Contains(result.Error, test.want) {
				t.Fatalf("result = %+v, want a refusal naming %q", result, test.want)
			}
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("a step ran after the copy was refused")
			}
		})
	}
}

func replaceWithLink(t *testing.T, path, target string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

// A run logs Codex in with the runner's OPENAI_API_KEY, but only into a
// private home: without the sandbox the home is the user's own, and a login
// there would replace their own Codex login.
func TestUnsandboxedLoginRunLeavesTheUsersCodexLogin(t *testing.T) {
	home := fakeHome(t)
	bin := t.TempDir()
	codex := "#!/bin/sh\nmkdir -p \"$HOME/.codex\"; cat > \"$HOME/.codex/logged-in\"\n"
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(codex), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("OPENAI_API_KEY", "sk-test-key")
	local := loginRunner(t, home)
	local.config.Env = []string{"OPENAI_API_KEY"}
	before := listFiles(t, home)
	if result, output := look(t, local, `true`); result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v\n%s", result, output)
	}
	if after := listFiles(t, home); !slices.Equal(before, after) {
		t.Fatalf("the run logged Codex in to the real home:\nbefore %v\nafter  %v", before, after)
	}
	local = sandboxedLoginRunner(t, home)
	local.config.Env = []string{"OPENAI_API_KEY"}
	if result, output := look(t, local, `cat "$HOME/.codex/logged-in"`); result.State != runner.StateSucceeded || output != "sk-test-key" {
		t.Fatalf("a sandboxed login run was not logged in: %+v\n%q", result, output)
	}
}
