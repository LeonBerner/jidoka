package runner

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// plantGitTraps configures every way dir's own git settings can make git run a
// program, each pointing at a script that appends to marker.
func plantGitTraps(t *testing.T, dir, marker string) {
	t.Helper()
	trap := filepath.Join(t.TempDir(), "trap.sh")
	script := "#!/bin/sh\nprintf '%s\\n' \"$(basename \"$0\") $*\" >> '" + marker + "'\n"
	if err := os.WriteFile(trap, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	hooks := filepath.Join(dir, ".git", "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, hook := range []string{
		"applypatch-msg", "pre-applypatch", "post-applypatch", "pre-commit", "commit-msg",
		"post-commit", "post-checkout", "post-merge", "post-rewrite", "reference-transaction",
		"pre-auto-gc", "fsmonitor-watchman",
	} {
		if err := os.WriteFile(filepath.Join(hooks, hook), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "info", "attributes"), []byte("* filter=trap diff=trap merge=trap\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, setting := range [][2]string{
		{"core.fsmonitor", trap + " fsmonitor"},
		{"core.pager", trap + " pager"},
		{"core.askPass", trap + " askpass"},
		{"filter.trap.clean", trap + " clean"},
		{"filter.trap.smudge", trap + " smudge"},
		{"filter.trap.required", "true"},
		{"diff.external", trap + " external-diff"},
		{"diff.trap.command", trap + " diff-command"},
		{"diff.trap.textconv", trap + " textconv"},
		{"merge.trap.driver", trap + " merge-driver %O %A %B"},
		{"credential.helper", "!" + trap + " credential"},
		{"commit.gpgSign", "true"},
		{"gpg.program", trap + " gpg"},
		{"log.showSignature", "true"},
		{"remote.origin.uploadpack", trap + " upload-pack"},
		{"hook.trap.command", trap + " config-hook"},
	} {
		runTestGit(t, dir, "config", setting[0], setting[1])
	}
	for _, event := range []string{"pre-commit", "post-commit", "reference-transaction", "applypatch-msg", "post-applypatch"} {
		runTestGit(t, dir, "config", "--add", "hook.trap.event", event)
	}
}

func readMarker(t *testing.T, marker string) string {
	t.Helper()
	body, err := os.ReadFile(marker)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(body)
}

func TestPlantedGitTrapsRunUnderPlainGit(t *testing.T) {
	bare := initBareRemote(t)
	dir := t.TempDir()
	runTestGit(t, dir, "clone", "--quiet", bare, ".")
	marker := filepath.Join(t.TempDir(), "marker")
	plantGitTraps(t, dir, marker)
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "-c", "filter.trap.required=false", "-c", "commit.gpgSign=false", "commit", "-qam", "change")
	runTestGit(t, dir, "-c", "diff.external=", "-c", "filter.trap.required=false", "diff", "--no-ext-diff", "--textconv", "HEAD~1")
	runTestGit(t, dir, "-c", "diff.external=", "-c", "filter.trap.required=false", "show", "--ext-diff", "HEAD")

	got := readMarker(t, marker)
	for _, want := range []string{"fsmonitor", "clean", "post-commit", "reference-transaction", "config-hook", "textconv", "diff-command"} {
		if !strings.Contains(got, want) {
			t.Errorf("plain git did not run the %s trap, so the test would not catch it; ran:\n%s", want, got)
		}
	}
}

func TestCheckpointRunsNoProgramTheWorkspaceConfigures(t *testing.T) {
	bare := initBareRemote(t)
	// target is cloned before origin/main moves, so restoring there has to
	// fetch the checkpoint's base commit from origin.
	target := t.TempDir()
	runTestGit(t, target, "clone", "--quiet", bare, ".")

	source := t.TempDir()
	runTestGit(t, source, "clone", "--quiet", bare, ".")
	writeFile := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(source, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("base.txt", "base\n")
	runTestGit(t, source, "add", "base.txt")
	runTestGit(t, source, "commit", "-qm", "Advance main")
	runTestGit(t, source, "push", "--quiet", "origin", "main")
	runTestGit(t, source, "switch", "-qc", "side")
	writeFile("side.txt", "side\n")
	runTestGit(t, source, "add", "side.txt")
	runTestGit(t, source, "commit", "-qm", "Side")
	runTestGit(t, source, "switch", "-qc", "jidoka/j_1", "main")
	writeFile("feature.txt", "feature\n")
	runTestGit(t, source, "add", "feature.txt")
	runTestGit(t, source, "commit", "-qm", "Feature")
	// A merge makes capture squash the range with commit-tree.
	runTestGit(t, source, "merge", "--quiet", "--no-ff", "-m", "Merge side", "side")
	writeFile("README.md", "uncommitted\n")
	writeFile("untracked.txt", "untracked\n")

	marker := filepath.Join(t.TempDir(), "marker")
	plantGitTraps(t, source, marker)
	plantGitTraps(t, target, marker)
	env := append(os.Environ(), "HOME="+t.TempDir())

	cp, err := captureCheckpoint(Workspace{Directory: source, Control: t.TempDir(), Environment: env}, "jidoka/j_1", "main", "review")
	if err != nil {
		t.Fatalf("captureCheckpoint: %v", err)
	}
	if len(cp.Patch) == 0 || len(cp.Worktree) == 0 {
		t.Fatalf("checkpoint is missing commits or worktree: %+v", cp)
	}
	if got := readMarker(t, marker); got != "" {
		t.Fatalf("capture ran programs the workspace configured:\n%s", got)
	}

	if err := restoreCheckpoint(context.Background(), Workspace{Directory: target, Control: t.TempDir(), Environment: env}, cp, "", nil); err != nil {
		t.Fatalf("restoreCheckpoint: %v", err)
	}
	if got := readMarker(t, marker); got != "" {
		t.Fatalf("restore ran programs the workspace configured:\n%s", got)
	}
	for name, want := range map[string]string{"feature.txt": "feature\n", "side.txt": "side\n", "README.md": "uncommitted\n", "untracked.txt": "untracked\n"} {
		body, err := os.ReadFile(filepath.Join(target, name))
		if err != nil || string(body) != want {
			t.Errorf("restored %s = %q, %v; want %q", name, body, err, want)
		}
	}
}

// A submodule's own config is not the workspace's, so the overrides read from
// the workspace never name its drivers. Capture must not look inside one.
func TestCheckpointRunsNoProgramASubmoduleConfigures(t *testing.T) {
	bare := initBareRemote(t)
	source := t.TempDir()
	runTestGit(t, source, "clone", "--quiet", bare, ".")
	runTestGit(t, source, "switch", "-qc", "jidoka/j_1")
	sub := t.TempDir()
	runTestGit(t, sub, "init", "--quiet", "--initial-branch=main")
	if err := os.WriteFile(filepath.Join(sub, "f.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, ".gitattributes"), []byte("* filter=trap\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, sub, "add", ".")
	runTestGit(t, sub, "commit", "-qm", "files")
	runTestGit(t, source, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", sub, "sub")
	runTestGit(t, source, "commit", "-qm", "Add submodule")

	marker := filepath.Join(t.TempDir(), "marker")
	trap := filepath.Join(t.TempDir(), "trap.sh")
	if err := os.WriteFile(trap, []byte("#!/bin/sh\necho clean >> '"+marker+"'\ncat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, source, "config", "-f", filepath.Join(source, ".git", "modules", "sub", "config"), "filter.trap.clean", trap)
	if err := os.WriteFile(filepath.Join(source, "sub", "f.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A change of the workspace's own makes capture add and diff it too.
	if err := os.WriteFile(filepath.Join(source, "notes.txt"), []byte("notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// So does a repository the step made inside the workspace, which git
	// add finds as a new submodule.
	nested := filepath.Join(source, "nested")
	runTestGit(t, source, "clone", "--quiet", sub, nested)
	runTestGit(t, nested, "config", "filter.trap.clean", trap)
	if err := os.WriteFile(filepath.Join(nested, "f.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	env := append(os.Environ(), "HOME="+t.TempDir())
	if _, err := captureCheckpoint(Workspace{Directory: source, Control: t.TempDir(), Environment: env}, "jidoka/j_1", "main", "review"); err != nil {
		t.Fatalf("captureCheckpoint: %v", err)
	}
	if got := readMarker(t, marker); got != "" {
		t.Fatalf("capture ran a program the submodule configured:\n%s", got)
	}
}

func TestNamedGitOverridesTurnOffEveryNamedProgram(t *testing.T) {
	got := namedGitOverrides([]string{
		"core.bare",
		"filter.lfs.clean",
		"filter.lfs.smudge",
		"diff.my.driver.textconv",
		"merge.Ours.driver",
		"hook.lint.event",
		"credential.https://example.com.helper",
		"remote.origin.url",
		"user.name",
	})
	want := [][2]string{
		{"filter.lfs.clean", ""}, {"filter.lfs.smudge", ""}, {"filter.lfs.process", ""}, {"filter.lfs.required", "false"},
		{"diff.my.driver.command", ""}, {"diff.my.driver.textconv", ""},
		{"merge.Ours.driver", ""},
		{"hook.lint.enabled", "false"},
		{"credential.https://example.com.helper", ""},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("namedGitOverrides =\n%v\nwant\n%v", got, want)
	}
}

// stepSideGit lists the files that run git for a step, inside the step's own
// boundary, rather than for the runner on the host.
var stepSideGit = []string{
	"internal/cli/ship.go",                 // jidoka ship, run by a step
	"internal/forge/forgejo/step.go",       // jidoka forge clone, run by a step
	"internal/fakeforgejo/fakeforgejo.go",  // a test server's own bare repositories
	"internal/forge/forgetest/contract.go", // the Forge contract's own test repositories
}

func TestOnlyWorkspaceGitRunsGit(t *testing.T) {
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if name := entry.Name(); name == "node_modules" || (strings.HasPrefix(name, ".") && path != root) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		if relative == "internal/runner/workspacegit.go" || slices.Contains(stepSideGit, relative) {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (selector.Sel.Name != "Command" && selector.Sel.Name != "CommandContext") {
				return true
			}
			for _, arg := range call.Args {
				if literal, ok := arg.(*ast.BasicLit); ok && literal.Kind == token.STRING {
					if value, err := strconv.Unquote(literal.Value); err == nil && value == "git" {
						t.Errorf("%s runs git directly; run git on a workspace through workspaceGit, or list a step-side file in stepSideGit", relative)
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
