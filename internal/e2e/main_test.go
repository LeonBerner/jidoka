package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/internal/splittest"
)

var tsuneBin string

func TestMain(m *testing.M) {
	if os.Getenv("TSUNE_TEST_ROLE") == "linger" {
		time.Sleep(10 * time.Minute)
		os.Exit(0)
	}
	// Git in the tests' repositories, the steps' included, ignores the
	// machine's global configuration, so one that signs every commit runs
	// them as CI does.
	if err := os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// On PostgreSQL every test runs a scheduler and API replicas, about 20
	// connections in all. So more than 3 tests at once would overrun the
	// server's default limit of 100.
	if os.Getenv(apiReplicasEnv) != "" && os.Getenv(splittest.ProcessesEnv) == "" {
		if err := os.Setenv(splittest.ProcessesEnv, "3"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if tsuneBin = os.Getenv(tsuneBinEnv); tsuneBin != "" {
		os.Exit(splittest.Main(m))
	}
	directory, err := os.MkdirTemp("", "tsune-e2e-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	build := exec.Command("go", "build", "-o", filepath.Join(directory, "tsune"), "github.com/LeonBerner/tsune/cmd/tsune")
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "build tsune:", err)
		os.Exit(1)
	}
	tsuneBin = directory
	// The sandbox opens no folder of PATH that holds the home, so the home is not beside the binary.
	home, err := os.MkdirTemp("", "tsune-e2e-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for name, value := range map[string]string{tsuneBinEnv: directory, "HOME": home} {
		if err := os.Setenv(name, value); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	code := splittest.Main(m)
	_ = os.RemoveAll(directory)
	_ = os.RemoveAll(home)
	os.Exit(code)
}

const tsuneBinEnv = "TSUNE_E2E_BIN"

func TestGoSeesTheCodeOfTheBinary(t *testing.T) {
	for _, folder := range []string{"../../cmd/tsune", "../cli", "../updater"} {
		if _, err := os.ReadDir(folder); err != nil {
			t.Fatal(err)
		}
	}
}
