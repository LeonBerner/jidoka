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

// From root to any other user, the kernel clears every capability, so a step
// keeps none of the runner's.
func configureProcess(cmd *exec.Cmd, user *syscall.Credential) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Credential: user}
}

// stepNiceness keeps steps from starving the control plane and anything else
// on the machine when they share its CPUs. Without contention it changes nothing.
const stepNiceness = 10

// SysProcAttr has no field for the niceness, so it is set just after the start.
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
	// When a scan fails, the runner still kills all that the other scan and the
	// step's own group hold.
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
	// Darwin can briefly return EPERM during the reap of an exited group.
	// Only ignore it once a probe confirms the group is gone. An accessible or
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

type processEntry struct{ pid, parent, group int }

// Names and command lines never confer ownership: only the PPID does.
func processDescendants(root int) ([]int, error) {
	table, err := processTable()
	if err != nil {
		return nil, fmt.Errorf("find the descendants of step %d outside its process group: %w", root, err)
	}
	return descendantsIn(table, root), nil
}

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

// ps on macOS hides the environment of system programs, such as the shell that
// runs a step. So the marked processes alone would leave that shell to run the
// rest of its script, and killFamilies kills their whole groups. A step leads a
// group of its own, so its group holds nothing else.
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

const ownerVariable = "JIDOKA_PROCESS_OWNER"

// Do not log ps output: it holds process environments. ps runs as the step's
// user, since a root runner without CAP_SYS_PTRACE cannot read the environments
// of another user.
func ownedProcesses(user *syscall.Credential, markers map[string]bool) ([]int, error) {
	raw, err := scanEnvironments(user)
	if err != nil {
		return nil, fmt.Errorf("find the processes that hold the owner marker: %w", err)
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

// The scan leads a group of its own, so a signal to the runner's group does not
// reach it. A signal from elsewhere, such as systemd to the whole cgroup, can
// still stop it, so it runs once more.
func scanEnvironments(user *syscall.Credential) ([]byte, error) {
	var err error
	for range 2 {
		var raw []byte
		raw, err = scanEnvironmentsOnce(user)
		if err == nil {
			return raw, nil
		}
		if !killedBySignal(err) {
			return nil, err
		}
	}
	return nil, err
}

// The scan is bounded so an unhealthy host cannot hang cancellation.
func scanEnvironmentsOnce(user *syscall.Credential) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	scan := exec.CommandContext(ctx, "ps", "axeww", "-o", "pid=,command=")
	// The scan runs as the step user, whose processes could read its environment.
	scan.Env = []string{}
	scan.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Credential: user}
	raw, err := scan.Output()
	if err != nil && ctx.Err() != nil {
		return nil, fmt.Errorf("ps took longer than 2s: %w", ctx.Err())
	}
	return raw, err
}

func killedBySignal(err error) bool {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return false
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	return ok && status.Signaled()
}

func signalProcessGroup(process *os.Process, sig syscall.Signal) error {
	if process == nil {
		return nil
	}
	return syscall.Kill(-process.Pid, sig)
}
