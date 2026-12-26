//go:build darwin || linux

package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/runner"
	"github.com/LeonBerner/tsune/internal/sandbox"
)

func wantRefusedWrite(t *testing.T, code int, stderr string, names ...string) {
	t.Helper()
	if code != 2 || strings.Contains(stderr, "runner connecting to") {
		t.Fatalf("the runner started: exit code = %d, stderr = %q", code, stderr)
	}
	for _, want := range append(names, "sandbox.write", "Name another folder") {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr %q lacks %q", stderr, want)
		}
	}
}

func canonicalFolder(t *testing.T) string {
	t.Helper()
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return folder
}

func linkIn(t *testing.T, target, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func TestRunnerStartRefusesToLetAStepWriteTheFactory(t *testing.T) {
	const pipeline = "pipelines/default.yaml"
	for _, test := range []struct {
		name, write, names string
		prepare            func(t *testing.T, folder string)
	}{
		{"the factory", "factory", "factory", func(t *testing.T, folder string) { writeConfigFile(t, folder, "factory/"+pipeline, "") }},
		{"a factory that is not there yet", "factory", "factory", nil},
		{"a folder in the factory", "factory/pipelines", "factory", func(t *testing.T, folder string) { writeConfigFile(t, folder, "factory/"+pipeline, "") }},
		{"a file in the factory", "factory/" + pipeline, "factory", func(t *testing.T, folder string) { writeConfigFile(t, folder, "factory/"+pipeline, "") }},
		{"the folder that the factory links to", "real", "real", func(t *testing.T, folder string) {
			writeConfigFile(t, folder, "real/"+pipeline, "")
			linkIn(t, "real", filepath.Join(folder, "factory"))
		}},
		{"the folder around the one that the factory links to", "around", "around/real", func(t *testing.T, folder string) {
			writeConfigFile(t, folder, "around/real/"+pipeline, "")
			linkIn(t, "around/real", filepath.Join(folder, "factory"))
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			folder := newRunnerFolder(t)
			if test.prepare != nil {
				test.prepare(t, folder)
			}
			path := writeConfigFile(t, folder, "runner.yaml", sandboxedRunnerBody+"  write: ["+test.write+"]\n")
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			var stderr bytes.Buffer
			code := Execute(ctx, []string{"runner", "start", "--config=" + path}, strings.NewReader(""), io.Discard, &stderr, "test")
			wantRefusedWrite(t, code, stderr.String(), filepath.Join(folder, test.write), filepath.Join(folder, test.names))
		})
	}
	t.Run("a link to the factory", func(t *testing.T) {
		folder := newRunnerFolder(t)
		writeConfigFile(t, folder, "factory/"+pipeline, "")
		linkIn(t, filepath.Join(folder, "factory"), filepath.Join(folder, "to-factory"))
		path := writeConfigFile(t, folder, "runner.yaml", sandboxedRunnerBody+"  write: [to-factory]\n")
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		var stderr bytes.Buffer
		code := Execute(ctx, []string{"runner", "start", "--config=" + path}, strings.NewReader(""), io.Discard, &stderr, "test")
		wantRefusedWrite(t, code, stderr.String(), filepath.Join(folder, "factory"))
	})
}

func copyOfTsune(t *testing.T, path string) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	from, err := os.Open(executable)
	if err != nil {
		t.Fatal(err)
	}
	defer from.Close()
	to, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(to, from); err != nil {
		t.Fatal(err)
	}
	if err := to.Close(); err != nil {
		t.Fatal(err)
	}
}

func startTsune(t *testing.T, program, config string) (code int, stderr string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, program, "runner", "start", "--config="+config)
	command.Env = append(os.Environ(), asTsuneEnv+"=1")
	command.Cancel = func() error { return command.Process.Signal(os.Interrupt) }
	command.WaitDelay = 5 * time.Second
	var said bytes.Buffer
	command.Stderr = &said
	if err := command.Run(); command.ProcessState == nil {
		t.Fatal(err)
	}
	return command.ProcessState.ExitCode(), said.String()
}

func TestRunnerStartRefusesToLetAStepWriteTsune(t *testing.T) {
	for _, test := range []struct{ name, program, write, names string }{
		{"the folder of the program", "real/bin/tsune", "real/bin", "real/bin/tsune"},
		{"the folder around it", "real/bin/tsune", "real", "real/bin/tsune"},
		{"the program", "real/bin/tsune", "real/bin/tsune", "real/bin/tsune"},
		{"a link to the folder", "real/bin/tsune", "to-bin", "real/bin/tsune"},
		{"the folder that a link leads to", "links/tsune", "real/bin", "real/bin/tsune"},
		{"the folder of the link", "links/tsune", "links", "links/tsune"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.write == "links" && runtime.GOOS != "darwin" {
				t.Skip("Linux does not tell a program which link started it")
			}
			folder, programs := newRunnerFolder(t), canonicalFolder(t)
			copyOfTsune(t, filepath.Join(programs, "real", "bin", "tsune"))
			linkIn(t, filepath.Join(programs, "real", "bin", "tsune"), filepath.Join(programs, "links", "tsune"))
			linkIn(t, filepath.Join(programs, "real", "bin"), filepath.Join(programs, "to-bin"))
			config := writeConfigFile(t, folder, "runner.yaml", sandboxedRunnerBody+"  write: ["+strconv.Quote(filepath.Join(programs, test.write))+"]\n")
			code, stderr := startTsune(t, filepath.Join(programs, test.program), config)
			names := []string{filepath.Join(programs, test.names)}
			if test.write != "to-bin" {
				names = append(names, filepath.Join(programs, test.write))
			}
			wantRefusedWrite(t, code, stderr, names...)
		})
	}
}

func TestAStepReadsTheFactoryAndRunsTsune(t *testing.T) {
	folder, output := newRunnerFolder(t), canonicalFolder(t)
	t.Setenv("TSUNE_READ_TOKEN", "fixture-read")
	writeConfigFile(t, folder, "factory/file", "# the text of factory/file\n")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := writeConfigFile(t, folder, "runner.yaml", sandboxedRunnerBody+"  read: [factory, "+strconv.Quote(filepath.Dir(executable))+"]\n  write: ["+strconv.Quote(output)+"]\n")
	var stderr bytes.Buffer
	executor, err := executorOf(t, &commandOptions{configPath: path, stderr: &stderr})
	if err != nil {
		t.Fatal(err)
	}
	seen := filepath.Join(output, "seen")
	result := executor.Execute(t.Context(), runnerv1.RunRequest{
		RunID: "run_0123456789abcdef01234567", JobID: "check", Pipeline: "default", Repository: "owner/repo", Branch: "tsune/test",
		Steps:         []runnerv1.Step{{Name: "read", Run: "cat '" + filepath.Join(folder, "factory", "file") + "' > '" + seen + "' && " + asTsuneEnv + "=1 '" + executable + "' --help >> '" + seen + "'"}},
		TimeoutMillis: time.Minute.Milliseconds(), GitName: "bot", GitEmail: "bot@example.test",
	})
	body, err := os.ReadFile(seen)
	if err != nil || result.State != runner.StateSucceeded || !strings.HasPrefix(string(body), "# the text of factory/file\n") || !strings.Contains(string(body), "Usage:") {
		t.Fatalf("result = %+v, the step read %q, %v", result, body, err)
	}
	if strings.Contains(stderr.String(), "warning") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func warningsOf(t *testing.T, folder, settings string) []string {
	t.Helper()
	t.Setenv("TSUNE_READ_TOKEN", "fixture-read")
	path := writeConfigFile(t, folder, "runner.yaml", sandboxedRunnerBody+settings)
	var stderr bytes.Buffer
	if _, err := executorOf(t, &commandOptions{configPath: path, stderr: &stderr}); err != nil {
		t.Fatal(err)
	}
	var found []string
	for line := range strings.Lines(stderr.String()) {
		if strings.Contains(line, "warning") {
			found = append(found, line)
		}
	}
	return found
}

func TestARunnerWarnsOnceThatNoStepCanRunTsune(t *testing.T) {
	folder := newRunnerFolder(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	executable, _, err = sandbox.Follow(executable)
	if err != nil {
		t.Fatal(err)
	}
	for name, closed := range map[string]string{"the folder of tsune": filepath.Dir(executable), "tsune": executable} {
		found := warningsOf(t, folder, "  deny: ["+strconv.Quote(closed)+"]\n")
		if len(found) != 1 {
			t.Errorf("%s in sandbox.deny gives the warnings %q, want one", name, found)
			continue
		}
		for _, want := range []string{"tsune: warning: ", "no step can run " + executable, closed, "another folder"} {
			if !strings.Contains(found[0], want) {
				t.Errorf("the warning %q lacks %q", found[0], want)
			}
		}
	}
	if found := warningsOf(t, folder, "  deny: [private]\n"); len(found) != 0 {
		t.Errorf("a tsune that each step can run gives %q", found)
	}
}

func TestARunnerWarnsOnceThatSandboxDenyNamesNothing(t *testing.T) {
	folder := newRunnerFolder(t)
	for _, name := range []string{"config.yaml", "state"} {
		if err := os.RemoveAll(filepath.Join(folder, name)); err != nil {
			t.Fatal(err)
		}
	}
	linkIn(t, "private", filepath.Join(folder, "to-private"))
	if found := warningsOf(t, folder, "  deny: [private, to-private]\n"); len(found) != 0 {
		t.Errorf("entries that exist give %q", found)
	}
	missing := filepath.Join(folder, "privat")
	found := warningsOf(t, folder, "  deny: [private, privat]\n")
	if len(found) != 1 {
		t.Fatalf("an entry that does not exist gives the warnings %q, want one", found)
	}
	for _, want := range []string{"tsune: warning: sandbox.deny: ", missing + " does not exist"} {
		if !strings.Contains(found[0], want) {
			t.Errorf("the warning %q lacks %q", found[0], want)
		}
	}
}
