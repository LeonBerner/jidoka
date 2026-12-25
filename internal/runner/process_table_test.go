//go:build darwin || linux

package runner

import (
	"bufio"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func TestTheProcessTableMatchesPs(t *testing.T) {
	before := psTable(t)
	table, err := processTable()
	if err != nil {
		t.Fatal(err)
	}
	after := psTable(t)
	read := map[int]processEntry{}
	for _, entry := range table {
		read[entry.pid] = entry
	}
	compared := 0
	for pid, want := range before {
		entry, ok := read[pid]
		if !ok || after[pid] != want {
			continue // The process ended, or changed its parent or group, between the reads.
		}
		compared++
		if entry != want {
			t.Errorf("process %d: table has parent %d and group %d, ps has %d and %d", pid, entry.parent, entry.group, want.parent, want.group)
		}
	}
	self, ok := read[os.Getpid()]
	if !ok || self.parent != os.Getppid() || self.group != syscall.Getpgrp() {
		t.Fatalf("table entry of this process = %+v, %t", self, ok)
	}
	if compared < len(table)/2 {
		t.Fatalf("ps and the table share %d of %d processes", compared, len(table))
	}
}

func psTable(t *testing.T) map[int]processEntry {
	t.Helper()
	raw, err := exec.Command("ps", "-axo", "pid=,ppid=,pgid=").Output()
	if err != nil {
		t.Fatal(err)
	}
	table := map[int]processEntry{}
	for line := range strings.Lines(string(raw)) {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			continue
		}
		pid, _ := strconv.Atoi(fields[0])
		parent, _ := strconv.Atoi(fields[1])
		group, _ := strconv.Atoi(fields[2])
		table[pid] = processEntry{pid, parent, group}
	}
	return table
}

func TestCleanupSurvivesSIGTERMToTheRunnersGroup(t *testing.T) {
	toolPath := filepath.Join(t.TempDir(), "tool.pid")
	runner := exec.Command(os.Args[0], "-test.run=^TestTerminatedGroupHelper$")
	runner.Env = append(os.Environ(), "JIDOKA_GROUP_HELPER=runner", "JIDOKA_GROUP_TOOL="+toolPath)
	// The helper signals its whole group, so it must not share the group of go test.
	runner.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	output, err := runner.CombinedOutput()
	raw, _ := os.ReadFile(toolPath)
	tool, _ := strconv.Atoi(string(raw))
	if tool > 0 {
		defer syscall.Kill(tool, syscall.SIGKILL)
	}
	if err != nil {
		t.Fatalf("cleanup under SIGTERM: %v\n%s", err, output)
	}
	if tool <= 0 {
		t.Fatalf("no tool started\n%s", output)
	}
	for range 100 {
		if syscall.Kill(tool, 0) == syscall.ESRCH {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("tool %d in a process group of its own survived", tool)
}

func TestTheOwnerScanRunsAgainWhenSignalsStopIt(t *testing.T) {
	bin := t.TempDir()
	tries := filepath.Join(bin, "tries")
	script := "#!/bin/sh\necho try >> '" + tries + "'\nn=0\nwhile read -r _; do n=$((n+1)); done < '" + tries + "'\n" +
		"[ $n -gt 7 ] || kill -TERM $$\necho '4242 tool " + contract.ProcessOwnerEnv + "=marker'\n"
	if err := os.WriteFile(filepath.Join(bin, "ps"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	owned, err := ownedProcesses(nil, map[string]bool{"marker": true})
	if err != nil || len(owned) != 1 || owned[0] != 4242 {
		t.Fatalf("owned = %v, %v, want process 4242", owned, err)
	}
}

// The helper plays three roles: the runner, a step, and a tool PTY of the step.
// The tool leads a process group of its own.
func TestTerminatedGroupHelper(t *testing.T) {
	switch os.Getenv("JIDOKA_GROUP_HELPER") {
	case "runner":
		os.Exit(runTerminatedGroup())
	case "step":
		tool := exec.Command(os.Args[0], "-test.run=^TestTerminatedGroupHelper$")
		tool.Env = append(os.Environ(), "JIDOKA_GROUP_HELPER=tool")
		tool.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := tool.Start(); err != nil {
			os.Exit(2)
		}
		_ = os.WriteFile(os.Getenv("JIDOKA_GROUP_TOOL"), []byte(strconv.Itoa(tool.Process.Pid)), 0o600)
		os.Stdout.WriteString("ready\n")
		_ = tool.Wait()
		os.Exit(0)
	case "tool":
		time.Sleep(time.Minute)
		os.Exit(0)
	}
}

func runTerminatedGroup() int {
	terminated := make(chan os.Signal, 1)
	signal.Notify(terminated, syscall.SIGTERM)
	marker := "owner-sigterm-test"
	step := exec.Command(os.Args[0], "-test.run=^TestTerminatedGroupHelper$")
	step.Env = append(os.Environ(), "JIDOKA_GROUP_HELPER=step", contract.ProcessOwnerEnv+"="+marker)
	configureProcess(step, nil)
	stdout, err := step.StdoutPipe()
	if err != nil {
		return 3
	}
	if err := step.Start(); err != nil {
		return 3
	}
	if _, err := bufio.NewReader(stdout).ReadString('\n'); err != nil {
		return 4
	}
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-done:
				return
			default:
				_ = syscall.Kill(0, syscall.SIGTERM)
				time.Sleep(time.Millisecond)
			}
		}
	}()
	// On a busy machine the cleanup can end before the loop sends a signal.
	// And a signal reaches the channel some time after the kernel delivers it.
	select {
	case <-terminated:
	case <-time.After(10 * time.Second):
		os.Stderr.WriteString("no SIGTERM reached the runner\n")
		return 5
	}
	reaped := make(chan struct{})
	go func() {
		_ = step.Wait()
		close(reaped)
	}()
	err = terminateProcessTree(step.Process, processOwner{marker: marker})
	close(done)
	<-stopped
	<-reaped
	if err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		return 1
	}
	return 0
}
