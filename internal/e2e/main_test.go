package e2e

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/api/runner/sdk"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/fakegh"
	"github.com/LeonBerner/tsune/internal/porttest"
	"github.com/LeonBerner/tsune/internal/splittest"
)

var tsuneBin string

func TestMain(m *testing.M) {
	if os.Getenv("TSUNE_TEST_ROLE") == "linger" {
		time.Sleep(10 * time.Minute)
		os.Exit(0)
	}
	porttest.Refuse()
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
		os.Exit(porttest.Code(splittest.Main(m), ""))
	}
	directory, err := os.MkdirTemp("", "tsune-e2e-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	build := exec.Command("go", "build", "-tags", "porttest", "-o", filepath.Join(directory, "tsune"), "github.com/LeonBerner/tsune/cmd/tsune")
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
	for name, value := range map[string]string{tsuneBinEnv: directory, "HOME": home, config.ListenEnv: "127.0.0.1:0"} {
		if err := os.Setenv(name, value); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if err := fakegh.Refuse(directory, filepath.Join(directory, "refused")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := porttest.Code(splittest.Main(m), filepath.Join(directory, "refused"))
	_ = os.RemoveAll(directory)
	_ = os.RemoveAll(home)
	os.Exit(code)
}

const tsuneBinEnv = "TSUNE_E2E_BIN"

// nobody is an address for documentation, so a guard that fails cannot reach the server of a person.
const nobody = "http://192.0.2.1:" + porttest.DefaultPort

func TestNoTsuneOfATestReachesTheServerOfAPerson(t *testing.T) {
	directory := t.TempDir()
	if err := os.Link(filepath.Join(tsuneBin, "tsune"), filepath.Join(directory, "tsune")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, filepath.Join(directory, "tsune"), "reload", "--url", nobody, "--token", "token")
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + directory}
	output, err := command.CombinedOutput()
	if err == nil || !strings.Contains(string(output), porttest.ErrDefaultPort.Error()) {
		t.Errorf("err = %v, want a refusal of the default port:\n%s", err, output)
	}
	if code := porttest.Code(0, filepath.Join(directory, "refused")); code != 1 {
		t.Errorf("code = %d, want the refusal to fail the tests", code)
	}
}

func TestNoRunnerInATestReachesTheServerOfAPerson(t *testing.T) {
	porttest.ExpectRefusals(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, err := sdk.RefreshToken(ctx, nobody, "token", "run"); err == nil || !strings.Contains(err.Error(), porttest.ErrDefaultPort.Error()) {
		t.Errorf("err = %v, want a refusal of the default port", err)
	}
}

func TestGoSeesTheCodeOfTheBinary(t *testing.T) {
	for _, folder := range []string{"../../cmd/tsune", "../cli", "../updater"} {
		if _, err := os.ReadDir(folder); err != nil {
			t.Fatal(err)
		}
	}
}
