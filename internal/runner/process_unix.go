//go:build darwin || linux

package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// configureProcess starts cmd in a process group of its own, as user. A nil
// user is the runner's own. From root to any other user, the kernel clears
// every capability, so a step keeps none of the runner's.
func configureProcess(cmd *exec.Cmd, user *syscall.Credential) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Credential: user}
}

// stepNiceness keeps steps from starving the control plane and anything else
// on the machine when they share its CPUs. Without contention it changes nothing.
const stepNiceness = 10

// lowerPriority sets the niceness of the step's process group just after it
// starts, because SysProcAttr has no field for it. What the step forks later
// inherits it.
func lowerPriority(process *os.Process) error {
	if err := syscall.Setpriority(syscall.PRIO_PGRP, process.Pid, stepNiceness); err != nil {
		return fmt.Errorf("set niceness %d: %w", stepNiceness, err)
	}
	return nil
}

func terminateProcessTree(process *os.Process, owner processOwner) error {
	if process == nil {
		return nil
	}
	// Snapshot ancestry before stopping the harness: tool PTYs can create their
	// own process groups, so signalling only the harness group misses them.
	descendants, scanErr := processDescendants(process.Pid)
	if owner.marker != "" {
		owned, err := ownedProcesses(owner.user, map[string]bool{owner.marker: true})
		scanErr = errors.Join(scanErr, err)
		seen := map[int]bool{process.Pid: true}
		for _, pid := range descendants {
			seen[pid] = true
		}
		for _, pid := range owned {
			if !seen[pid] {
				descendants = append(descendants, pid)
				seen[pid] = true
			}
		}
	}
	var cleanupErr error
	for i := len(descendants) - 1; i >= 0; i-- {
		pid := descendants[i]
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			cleanupErr = errors.Join(cleanupErr, fmt.Errorf("stop descendant %d: %w", pid, err))
		}
	}
	err := syscall.Kill(-process.Pid, syscall.SIGKILL)
	if ignorableProcessTreeTerminationError(err, func() error {
		return syscall.Kill(-process.Pid, 0)
	}) {
		return errors.Join(scanErr, cleanupErr)
	}
	return errors.Join(err, scanErr, cleanupErr)
}

func ignorableProcessTreeTerminationError(err error, probeProcessGroup func() error) bool {
	if errors.Is(err, syscall.ESRCH) {
		return true
	}
	if runtime.GOOS != "darwin" || !errors.Is(err, syscall.EPERM) {
		return false
	}
	// Darwin can briefly return EPERM while an exited group is being reaped.
	// Only ignore it once a probe confirms the group is gone; an accessible or
	// persistently inaccessible group must still report the cleanup failure.
	for attempt := 0; attempt < 6; attempt++ {
		probeErr := probeProcessGroup()
		if errors.Is(probeErr, syscall.ESRCH) {
			return true
		}
		if !errors.Is(probeErr, syscall.EPERM) || attempt == 5 {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func processExitCode(state *os.ProcessState) int {
	if exitCode := state.ExitCode(); exitCode >= 0 {
		return exitCode
	}
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return 1
}

func terminatedExitCode() int {
	return 128 + int(syscall.SIGKILL)
}

// processEntry is one running process.
type processEntry struct{ pid, parent, group int }

// ps is available on both supported Unix hosts. Bound the scan so an unhealthy
// host cannot hang cancellation.
func processTable() ([]processEntry, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	list := exec.CommandContext(ctx, "ps", "-axo", "pid=,ppid=,pgid=")
	// A step of another run could read this process's environment.
	list.Env = []string{}
	raw, err := list.Output()
	if err != nil {
		return nil, err
	}
	var table []processEntry
	for line := range strings.Lines(string(raw)) {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			continue
		}
		pid, e1 := strconv.Atoi(fields[0])
		parent, e2 := strconv.Atoi(fields[1])
		group, e3 := strconv.Atoi(fields[2])
		if e1 == nil && e2 == nil && e3 == nil {
			table = append(table, processEntry{pid, parent, group})
		}
	}
	return table, nil
}

// processDescendants lists the processes below root. Only processes connected
// to it by PPID are selected; names and command lines never confer ownership.
func processDescendants(root int) ([]int, error) {
	table, err := processTable()
	if err != nil {
		return nil, fmt.Errorf("enumerate command descendants: %w", err)
	}
	return descendantsIn(table, root), nil
}

// descendantsIn lists the processes of table below roots, without the roots,
// each parent before its children.
func descendantsIn(table []processEntry, roots ...int) []int {
	children := map[int][]int{}
	for _, entry := range table {
		children[entry.parent] = append(children[entry.parent], entry.pid)
	}
	var result []int
	seen := map[int]bool{}
	for _, root := range roots {
		seen[root] = true
	}
	var visit func(int)
	visit = func(parent int) {
		for _, pid := range children[parent] {
			if !seen[pid] {
				seen[pid] = true
				result = append(result, pid)
				visit(pid)
			}
		}
	}
	for _, root := range roots {
		visit(root)
	}
	return result
}

// killFamilies kills owned, the rest of their process groups and everything
// below those. ps on macOS hides the environment of system programs such as
// the shell that runs a step, so the marked processes alone would leave that
// shell to run the rest of its script. A step leads a group of its own, so
// its group holds nothing else; the runner's own group is left alone. It
// returns why a kill failed apart from why the processes could not be listed.
func killFamilies(owned []int) (killErr, scanErr error) {
	table, err := processTable()
	if err != nil {
		return nil, fmt.Errorf("enumerate the processes of a lost run: %w", err)
	}
	groups := map[int]bool{}
	for _, entry := range table {
		if slices.Contains(owned, entry.pid) && entry.group > 1 && entry.group != syscall.Getpgrp() {
			groups[entry.group] = true
		}
	}
	family := slices.Clone(owned)
	for _, entry := range table {
		if groups[entry.group] && !slices.Contains(owned, entry.pid) {
			family = append(family, entry.pid)
		}
	}
	family = append(family, descendantsIn(table, family...)...)
	for _, pid := range family {
		if pid == os.Getpid() {
			continue
		}
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			killErr = errors.Join(killErr, fmt.Errorf("stop process %d: %w", pid, err))
		}
	}
	return killErr, nil
}

// ownerVariable carries a step's owner marker to every process it starts.
const ownerVariable = "JIDOKA_PROCESS_OWNER"

// ownedProcesses lists the processes other than this one that carry one of
// markers. A random per-execution marker is inherited by tools even after their
// parent exits. Do not log ps output: it contains process environments. This is
// cleanup ownership, not a sandbox; tools can deliberately remove inherited
// variables.
// ps runs as the step's user: a root runner without CAP_SYS_PTRACE cannot read
// another user's environments, so it would miss every detached process.
func ownedProcesses(user *syscall.Credential, markers map[string]bool) ([]int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	scan := exec.CommandContext(ctx, "ps", "axeww", "-o", "pid=,command=")
	// The scan runs as the step user, whose processes could read its environment.
	scan.Env = []string{}
	scan.SysProcAttr = &syscall.SysProcAttr{Credential: user}
	raw, err := scan.Output()
	if err != nil {
		return nil, fmt.Errorf("enumerate owned command processes: %w", err)
	}
	var result []int
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		for _, field := range fields[1:] {
			if marker, ok := strings.CutPrefix(field, ownerVariable+"="); ok && markers[marker] {
				if pid, e := strconv.Atoi(fields[0]); e == nil && pid != os.Getpid() {
					result = append(result, pid)
				}
				break
			}
		}
	}
	return result, nil
}

// signalProcessGroup sends sig to the command's process group, so a shell
// step's children get it too.
func signalProcessGroup(process *os.Process, sig syscall.Signal) error {
	if process == nil {
		return nil
	}
	return syscall.Kill(-process.Pid, sig)
}
