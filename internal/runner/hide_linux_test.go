package runner

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestHiddenFromStepsHelper(t *testing.T) {
	if os.Getenv("JIDOKA_TEST_HIDE") != "1" {
		return
	}
	if err := HideFromSteps(); err != nil {
		t.Fatal(err)
	}
	dumpable, err := unix.PrctlRetInt(unix.PR_GET_DUMPABLE, 0, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if dumpable != 0 {
		t.Fatalf("dumpable = %d", dumpable)
	}
}

// Only a process with CAP_SYS_PTRACE traces a process that is not dumpable, or
// reads its memory, descriptors and environment.
func TestTheRunnerHidesFromSteps(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(binary, "-test.run=^TestHiddenFromStepsHelper$", "-test.v")
	command.Env = append(os.Environ(), "JIDOKA_TEST_HIDE=1")
	output, err := command.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "--- PASS: TestHiddenFromStepsHelper") {
		t.Fatalf("err = %v, output:\n%s", err, output)
	}
}
