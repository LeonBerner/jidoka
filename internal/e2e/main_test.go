package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/splittest"
)

var jidokaBin string

func TestMain(m *testing.M) {
	if os.Getenv("JIDOKA_TEST_ROLE") == "linger" {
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
	if jidokaBin = os.Getenv(jidokaBinEnv); jidokaBin != "" {
		os.Exit(splittest.Main(m))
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
	if err := os.Setenv(jidokaBinEnv, directory); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := splittest.Main(m)
	_ = os.RemoveAll(directory)
	os.Exit(code)
}

const jidokaBinEnv = "JIDOKA_E2E_BIN"

func TestGoSeesTheCodeOfTheBinary(t *testing.T) {
	for _, folder := range []string{"../../cmd/jidoka", "../cli", "../updater"} {
		if _, err := os.ReadDir(folder); err != nil {
			t.Fatal(err)
		}
	}
}
