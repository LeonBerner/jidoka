package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeonBerner/tsune/internal/fakegh"
)

func untracked(t *testing.T, repository string) string {
	t.Helper()
	runGitCLI(t, repository, "init", "--quiet")
	return runGitCLI(t, repository, "status", "--porcelain", "--untracked-files=all")
}

func TestGitNeverSeesTheStateFolder(t *testing.T) {
	succeeds := func(t *testing.T, args ...string) {
		t.Helper()
		var stderr bytes.Buffer
		if code := Execute(t.Context(), args, strings.NewReader(""), &bytes.Buffer{}, &stderr, "test"); code != 0 {
			t.Fatalf("tsune %s exits with %d: %s", strings.Join(args, " "), code, stderr.String())
		}
	}
	const settings = "server:\n  listen: 127.0.0.1:0\ngithub:\n  handle: tsune-bot\n"
	for name, test := range map[string]struct {
		run  func(t *testing.T, directory string)
		made string
	}{
		"init": {func(t *testing.T, directory string) { succeeds(t, "init", directory) }, "runner.token"},
		"start": {func(t *testing.T, directory string) {
			writeConfigFile(t, directory, "factory/pipelines/default.yaml", "description: Test.\nsteps:\n  - name: work\n    run: \"true\"\n")
			startAndStop(t, writeConfigFile(t, directory, "config.yaml", settings))
		}, "commands.token"},
		"token create": {func(t *testing.T, directory string) {
			succeeds(t, "token", "create", "me", "--config", writeConfigFile(t, directory, "config.yaml", settings))
		}, "jobs.db"},
		"runner start": {func(t *testing.T, directory string) {
			writeConfigFile(t, directory, "state/runner.token", "token\n")
			startRunnerAndStop(t, writeConfigFile(t, directory, "runner.yaml", "control_plane: http://127.0.0.1:1\n"))
		}, "runner.token"},
	} {
		for _, before := range []string{"no folder", "a folder with no .gitignore"} {
			t.Run(name+" with "+before, func(t *testing.T) {
				fakegh.Install(t, "tsune-bot")
				directory := t.TempDir()
				if before != "no folder" {
					if err := os.Mkdir(filepath.Join(directory, "state"), 0o700); err != nil {
						t.Fatal(err)
					}
				}

				test.run(t, directory)

				if _, err := os.Stat(filepath.Join(directory, "state", test.made)); err != nil {
					t.Fatalf("the command did not use the state folder, so the test proves nothing: %v", err)
				}
				if seen := untracked(t, directory); strings.Contains(seen, "state/") {
					t.Errorf("git offers to commit the state:\n%s", seen)
				}
				if _, err := os.Lstat(filepath.Join(directory, ".gitignore")); !os.IsNotExist(err) {
					t.Errorf("err = %v, want no .gitignore beside the files of the person", err)
				}
			})
		}
	}
}

func startRunnerAndStop(t *testing.T, configPath string) (logs string) {
	t.Helper()
	t.Setenv("GH_TOKEN", "fixture")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stderr bytes.Buffer
	if code := Execute(ctx, []string{"runner", "start", "--config=" + configPath}, strings.NewReader(""), &bytes.Buffer{}, &stderr, "test"); code != 0 {
		t.Fatalf("runner start exits with %d: %s", code, stderr.String())
	}
	return stderr.String()
}

func TestTsuneKeepsTheGitignoreThatAPersonWrote(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	configPath := writeStartConfig(t)
	directory := filepath.Dir(configPath)
	files := map[string]string{".gitignore": "node_modules", "state/.gitignore": "*\n!notes.md\n"}
	for name, body := range files {
		writeConfigFile(t, directory, name, body)
	}

	startAndStop(t, configPath)
	if code := Execute(t.Context(), []string{"init", directory}, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}, "test"); code != 0 {
		t.Fatalf("init exits with %d", code)
	}

	for name, want := range files {
		if got, err := os.ReadFile(filepath.Join(directory, filepath.FromSlash(name))); err != nil || string(got) != want {
			t.Errorf("%s = %q, err = %v; want what the person wrote", name, got, err)
		}
	}
}

func TestARunnerWithItsTokenAndDataElsewhereWritesNothingBesideItsSettings(t *testing.T) {
	elsewhere, directory := t.TempDir(), t.TempDir()
	token := writeConfigFile(t, elsewhere, "token", "token\n")
	configPath := writeConfigFile(t, directory, "runner.yaml", "control_plane: http://127.0.0.1:1\ntoken_file: "+token+"\ndata_directory: "+filepath.Join(elsewhere, "data")+"\n")

	startRunnerAndStop(t, configPath)

	if entries, err := os.ReadDir(directory); err != nil || len(entries) != 1 {
		t.Errorf("the folder holds %v, err = %v; want only runner.yaml, because it can be a mount that nobody can write", entries, err)
	}
}
