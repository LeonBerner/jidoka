//go:build darwin || linux

package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/api/runner/sdk"
	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/fakegh"
	"github.com/LeonBerner/tsune/internal/runner"
	"github.com/LeonBerner/tsune/internal/sandbox"
)

func newRunnerFolder(t *testing.T) string {
	t.Helper()
	if _, err := sandbox.New(sandbox.Options{Home: t.TempDir()}); err != nil {
		t.Skipf("no sandbox here: %v", err)
	}
	fakegh.Install(t, "tsune-bot")
	t.Setenv("GH_TOKEN", "fixture")
	t.Setenv("SSH_AUTH_SOCK", "")
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"config.yaml", "state/jobs.db", "state/jobs.db-wal", "state/commands.token", "state/runner.token", "private/file", "beside"} {
		writeConfigFile(t, folder, name, "# the text of "+name+"\n")
	}
	return folder
}

const sandboxedRunnerBody = "# the text of runner.yaml\ncontrol_plane: http://127.0.0.1:1\nsandbox:\n  enabled: true\n"

func executorOf(t *testing.T, options *commandOptions) (sdk.Executor, error) {
	t.Helper()
	settings, err := loadRunnerConfig(options)
	if err != nil {
		return nil, err
	}
	if err := prepareRunnerState(options, settings); err != nil {
		return nil, err
	}
	return newExecutor(t.Context(), options, settings)
}

func TestAStepReadsNeitherTheSettingsNorTheStateBesideThem(t *testing.T) {
	folder := newRunnerFolder(t)
	output, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := writeConfigFile(t, folder, "runner.yaml", sandboxedRunnerBody+"  read: [.]\n  write: ["+strconv.Quote(output)+"]\n  deny: [private]\n")
	var stderr bytes.Buffer
	executor, err := executorOf(t, &commandOptions{configPath: path, stderr: &stderr})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stderr.String(), "sandbox.read") {
		t.Errorf("a folder around the settings gives a warning: %q", stderr.String())
	}
	seen := filepath.Join(output, "seen")
	names := []string{"runner.yaml", "config.yaml", "state/jobs.db", "state/jobs.db-wal", "state/commands.token", "state/runner.token", "private/file"}
	result := executor.Execute(t.Context(), runnerv1.RunRequest{
		RunID: "run_0123456789abcdef01234567", JobID: "check", Pipeline: "default", Repository: "owner/repo", Branch: "tsune/test",
		Steps:         []runnerv1.Step{{Name: "read", Run: "cd '" + folder + "' && cat beside " + strings.Join(names, " ") + " > '" + seen + "' || true"}},
		TimeoutMillis: time.Minute.Milliseconds(), GitName: "bot", GitEmail: "bot@example.test",
	})
	body, err := os.ReadFile(seen)
	if err != nil || result.State != runner.StateSucceeded || !strings.Contains(string(body), "# the text of beside\n") {
		t.Fatalf("result = %+v, the step read %q, %v", result, body, err)
	}
	for _, name := range names {
		if strings.Contains(string(body), "# the text of "+name+"\n") {
			t.Errorf("a step read %s", name)
		}
	}
}

func TestARunnerWarnsThatSandboxReadNamesItsState(t *testing.T) {
	folder := newRunnerFolder(t)
	path := writeConfigFile(t, folder, "runner.yaml", sandboxedRunnerBody+"  read: [state]\n")
	var stderr bytes.Buffer
	if _, err := executorOf(t, &commandOptions{configPath: path, stderr: &stderr}); err != nil {
		t.Fatal(err)
	}
	if strings.Count(stderr.String(), "tsune: warning: sandbox.read: ") != 1 || !strings.Contains(stderr.String(), filepath.Join(folder, "state")) {
		t.Errorf("stderr = %q, want one warning that names sandbox.read and the state folder", stderr.String())
	}
}

func TestRunnerStartRefusesToLetAStepWriteItsSettings(t *testing.T) {
	for _, test := range []struct {
		name, write, anyOf string
		prepare            func(t *testing.T, folder string)
	}{
		{"the folder of the settings", ".", "runner.yaml config.yaml state", nil},
		{"the settings of the server", "config.yaml", "config.yaml", nil},
		{"the settings of a server that has none yet", "config.yaml", "config.yaml", func(t *testing.T, folder string) {
			if err := os.Remove(filepath.Join(folder, "config.yaml")); err != nil {
				t.Fatal(err)
			}
		}},
		{"a folder in the state folder", "state/cache", "state", nil},
		{"the folder of the file that runner.yaml links to", "real", "real/runner.yaml", func(t *testing.T, folder string) {
			if err := os.Mkdir(filepath.Join(folder, "real"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Join(folder, "runner.yaml"), filepath.Join(folder, "real", "runner.yaml")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join("real", "runner.yaml"), filepath.Join(folder, "runner.yaml")); err != nil {
				t.Fatal(err)
			}
		}},
		{"a folder around sandbox.deny", "cache", "cache/private", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			folder := newRunnerFolder(t)
			path := writeConfigFile(t, folder, "runner.yaml", sandboxedRunnerBody+"  write: ["+test.write+"]\n  deny: [cache/private]\n")
			if test.prepare != nil {
				test.prepare(t, folder)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			var stderr bytes.Buffer
			code := Execute(ctx, []string{"runner", "start", "--config=" + path}, strings.NewReader(""), &bytes.Buffer{}, &stderr, "test")
			if code != 2 || strings.Contains(stderr.String(), "runner connecting to") {
				t.Fatalf("the runner started: exit code = %d, stderr = %q", code, stderr.String())
			}
			for _, want := range []string{"sandbox.write", filepath.Join(folder, test.write), "Name another folder"} {
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("stderr %q lacks %q", stderr.String(), want)
				}
			}
			if !slices.ContainsFunc(strings.Fields(test.anyOf), func(name string) bool { return strings.Contains(stderr.String(), filepath.Join(folder, name)) }) {
				t.Errorf("stderr %q names none of %s", stderr.String(), test.anyOf)
			}
		})
	}
}

func TestARunnerWithNoSettingsFileClosesTheFolderOfThePerson(t *testing.T) {
	folder := newMachine(t)
	settings, err := loadRunnerConfig(&commandOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"runner.yaml", "config.yaml", "state"} {
		if path := filepath.Join(folder, name); !slices.Contains(settings.Sandbox.Deny, path) {
			t.Errorf("the runner closes %q, want %s too", settings.Sandbox.Deny, path)
		}
	}
	wantAbsent(t, folder)
}
