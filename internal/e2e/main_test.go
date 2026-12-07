package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// jidokaBin holds a jidoka built from this tree, which steps run as jidoka,
// so a step that calls jidoka agent-log runs the real command.
var jidokaBin string

func TestMain(m *testing.M) {
	// Git in the tests' repositories, the steps' included, ignores the
	// machine's global configuration, so one that signs every commit runs
	// them as CI does.
	if err := os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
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
