//go:build darwin || linux

package runner

import (
	"bytes"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func TestAStepAndWhatItStartsRunAtALowerPriority(t *testing.T) {
	// Reading the prompt first waits until the runner has lowered the priority.
	script := `cat >/dev/null; ps -o nice= -p $$; sh -c 'ps -o nice= -p $$'`
	var stdout bytes.Buffer
	_, err := Execute(t.Context(), Options{
		Command:       Command{Name: "plan", Args: []string{"/bin/sh", "-c", script}, Timeout: testTimeout},
		Directory:     t.TempDir(),
		Prompt:        testPrompt,
		Environment:   os.Environ(),
		DataDirectory: t.TempDir(),
		Stdout:        &stdout,
		Stderr:        io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(stdout.String()); len(got) != 2 || got[0] != "10" || got[1] != "10" {
		t.Fatalf("niceness of the step and its child = %q, want 10 for both", stdout.String())
	}
}

func TestIgnorableProcessTreeTerminationError(t *testing.T) {
	probeCalled := false
	probe := func() error {
		probeCalled = true
		return nil
	}
	if !ignorableProcessTreeTerminationError(syscall.ESRCH, probe) {
		t.Fatal("ESRCH should be ignored")
	}
	if probeCalled {
		t.Fatal("ESRCH should not probe the process group")
	}
	for _, test := range []struct {
		name     string
		probeErr error
		want     bool
	}{
		{name: "group gone", probeErr: syscall.ESRCH, want: runtime.GOOS == "darwin"},
		{name: "group accessible", probeErr: nil},
		{name: "group inaccessible", probeErr: syscall.EPERM},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := ignorableProcessTreeTerminationError(syscall.EPERM, func() error { return test.probeErr }); got != test.want {
				t.Fatalf("EPERM ignored = %t, want %t on %s", got, test.want, runtime.GOOS)
			}
		})
	}
	if ignorableProcessTreeTerminationError(errors.New("unexpected"), probe) {
		t.Fatal("unexpected error should be preserved")
	}
}

func TestDarwinTerminationWaitsForGroupToDisappear(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Darwin process group cleanup")
	}
	calls := 0
	if !ignorableProcessTreeTerminationError(syscall.EPERM, func() error {
		calls++
		if calls == 1 {
			return syscall.EPERM
		}
		return syscall.ESRCH
	}) {
		t.Fatal("disappeared process group should be ignored")
	}
	if calls != 2 {
		t.Fatalf("probes = %d", calls)
	}
}
