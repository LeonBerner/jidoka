package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// jidokaBin holds a jidoka built from this tree, first on PATH for every
// test, so a step that calls jidoka agent-log runs the real command.
var jidokaBin string

func TestMain(m *testing.M) {
	directory, err := os.MkdirTemp("", "jidoka-e2e-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	build := exec.Command("go", "build", "-o", filepath.Join(directory, "jidoka"), "github.com/LeonBerner/jidoka/cmd/jidoka")
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "build jidoka:", err)
		os.Exit(1)
	}
	jidokaBin = directory
	code := m.Run()
	_ = os.RemoveAll(directory)
	os.Exit(code)
}
