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

	"github.com/LeonBerner/jidoka/internal/step/contract"
)

// From root to any other user, the kernel clears every capability, so a step
// keeps none of the runner's.
func configureProcess(cmd *exec.Cmd, user *syscall.Credential) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Credential: user}
}

// stepNiceness keeps steps from starving the control plane and anything else
// on the machine when they share its CPUs. Without contention it changes nothing.
const stepNiceness = 10

func terminateProcessTree(process *os.Process, owner processOwner) error {
	if process == nil {
		return nil
	}
	// Snapshot ancestry before stopping the harness: tool PTYs can create their
	// own process groups, so signalling only the harness group misses them.
	// When a scan fails, the runner still kills all that the other scan and the
	// step's own group hold.
	descendants, scanErr := processDescendants(process.Pid)
	slices.Reverse(descendants)
	cleanupErr := killAll(descendants)
	err := syscall.Kill(-process.Pid, syscall.SIGKILL)
	if !ignorableProcessTreeTerminationError(err, func() error {
		return syscall.Kill(-process.Pid, 0)
	}) {
		cleanupErr = errors.Join(err, cleanupErr)
	}
	// This scan can take seconds, so it comes after the kill: a cancelled step must not run on meanwhile.
	if owner.marker != "" {
		owned, err := ownedProcesses(context.Background(), owner.user, map[string]bool{owner.marker: true})
		scanErr = errors.Join(scanErr, err)
		cleanupErr = errors.Join(cleanupErr, killAll(owned))
	}
	return errors.Join(scanErr, cleanupErr)
}

func killAll(pids []int) error {
	var failed error
	for _, pid := range pids {
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			failed = errors.Join(failed, fmt.Errorf("stop process %d: %w", pid, err))
		}
	}
	return failed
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
	family = slices.DeleteFunc(family, func(pid int) bool { return pid == os.Getpid() })
	return killAll(family), nil
}

// Do not log ps output: it holds process environments. ps runs as the step's
// user, since a root runner without CAP_SYS_PTRACE cannot read the environments
// of another user.
func ownedProcesses(ctx context.Context, user *syscall.Credential, markers map[string]bool) ([]int, error) {
	raw, err := scanEnvironments(ctx, user, scanLimit, firstScanTry)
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
			if marker, ok := strings.CutPrefix(field, contract.ProcessOwnerEnv+"="); ok && markers[marker] {
				if pid, e := strconv.Atoi(fields[0]); e == nil && pid != os.Getpid() {
					result = append(result, pid)
				}
				break
			}
		}
	}
	return result, nil
}

// The scan is bounded so an unhealthy host cannot hang cancellation.
const (
	scanLimit    = 10 * time.Second
	firstScanTry = 2 * time.Second
	pipeGrace    = time.Second
)

func scanEnvironments(ctx context.Context, user *syscall.Credential, limit, try time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	start := time.Now()
	for ; ; time.Sleep(10 * time.Millisecond) {
		raw, err := scanEnvironmentsOnce(ctx, user, try)
		switch {
		case err == nil:
			return raw, nil
		case ctx.Err() != nil:
			return nil, fmt.Errorf("ps gave no answer in %s: %w", time.Since(start).Round(100*time.Millisecond), ctx.Err())
		case errors.Is(err, context.DeadlineExceeded), errors.Is(err, exec.ErrWaitDelay):
			try *= 2
		// A signal to the runner's group can still reach ps before ps has a group of its own.
		case !killedBySignal(err):
			return nil, err
		}
	}
}

func scanEnvironmentsOnce(ctx context.Context, user *syscall.Credential, try time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, try)
	defer cancel()
	scan := exec.CommandContext(ctx, "ps", "axeww", "-o", "pid=,command=")
	// The scan runs as the step user, whose processes could read its environment.
	scan.Env = []string{}
	scan.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Credential: user}
	// A child of a wrapped ps can keep the pipe open after ps ends.
	scan.WaitDelay = pipeGrace
	raw, err := scan.Output()
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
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
