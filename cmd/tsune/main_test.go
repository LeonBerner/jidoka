//go:build darwin || linux

package main

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/LeonBerner/tsune/internal/fakegh"
	"github.com/LeonBerner/tsune/internal/porttest"
)

func TestBinaryPrintsVersion(t *testing.T) {
	binary := buildBinary(t)
	output, err := exec.Command(binary, "version").CombinedOutput()
	if err != nil {
		t.Fatalf("version: %v: %s", err, output)
	}
	if strings.TrimSpace(string(output)) != "dev" {
		t.Fatalf("version = %q", output)
	}
}

func TestNoOtherProcessReadsARunnersEnvironment(t *testing.T) {
	fakegh.Install(t, "octo")
	binary := buildBinary(t)
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "runner.token"), []byte("token"), 0o600); err != nil {
		t.Fatal(err)
	}
	body := "control_plane: http://127.0.0.1:1\ntoken_file: runner.token\ndata_directory: data\ncredentials:\n  - name: HIDDEN_KEY\n    hosts: [api.example.test]\n"
	if err := os.WriteFile(filepath.Join(directory, "runner.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(binary, "runner", "start", "--config", filepath.Join(directory, "runner.yaml"))
	command.Env = append(os.Environ(), "HOME="+t.TempDir(), "HIDDEN_KEY=hidden-value", "GH_TOKEN=hidden-token", "GH_CONFIG_DIR="+directory, "GODEBUG=http2debug=0")
	stderr, err := command.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = command.Process.Kill(); _ = command.Wait() }()
	// It says this only after it reads HIDDEN_KEY.
	lines := bufio.NewScanner(stderr)
	for !strings.Contains(lines.Text(), "runner connecting") {
		if !lines.Scan() {
			t.Fatal("the runner did not start")
		}
		t.Log(lines.Text())
	}
	shown, err := exec.Command("ps", "eww", "-p", strconv.Itoa(command.Process.Pid)).CombinedOutput()
	if err != nil {
		t.Fatalf("ps: %v: %s", err, shown)
	}
	if !strings.Contains(string(shown), "GODEBUG=") {
		t.Fatalf("ps shows no environment at all, so this test proves nothing:\n%s", shown)
	}
	if strings.Contains(string(shown), "hidden-") {
		t.Fatalf("another process reads the runner's secrets:\n%s", shown)
	}
}

func buildBinary(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "tsune")
	if output, err := exec.Command("go", "build", "-tags", "porttest", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build tsune: %v: %s", err, output)
	}
	t.Cleanup(func() {
		if porttest.Code(0, filepath.Join(filepath.Dir(binary), "refused")) != 0 {
			t.Error("the program asked for the default port")
		}
	})
	return binary
}
