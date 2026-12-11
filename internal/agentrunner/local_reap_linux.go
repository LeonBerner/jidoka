package agentrunner

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	killAttempts = 50
	killPause    = 100 * time.Millisecond
)

// killProcessesOf kills every process whose real UID is user's, and returns
// once none is left. It fails when one is still running after
// killAttempts tries.
func killProcessesOf(user *syscall.Credential) error {
	var left []int
	for range killAttempts {
		// Run as user, kill -9 -1 signals every other process of user in one
		// pass, so a fork that races it fails. It also fails when no process
		// is left to signal, so only the scan counts.
		kill := exec.Command("/bin/sh", "-c", "kill -9 -1")
		kill.Env = []string{}
		kill.SysProcAttr = &syscall.SysProcAttr{Credential: user}
		_ = kill.Run()
		var err error
		if left, err = processesOf(user.Uid); err != nil || len(left) == 0 {
			return err
		}
		time.Sleep(killPause)
	}
	return fmt.Errorf("processes %v of UID %d are still running after SIGKILL", left, user.Uid)
}

// processesOf lists the processes whose real UID is uid. A zombie or dead
// process has exited and only waits for its parent to collect it, so it is
// not listed.
func processesOf(uid uint32) ([]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	want := strconv.FormatUint(uint64(uid), 10)
	var found []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		// A process that exited since the listing has no status left.
		status, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "status"))
		if err != nil {
			continue
		}
		var state, realUID string
		for line := range strings.Lines(string(status)) {
			if value, ok := strings.CutPrefix(line, "State:"); ok {
				state = strings.TrimSpace(value)
			} else if value, ok := strings.CutPrefix(line, "Uid:"); ok {
				if fields := strings.Fields(value); len(fields) > 0 {
					realUID = fields[0]
				}
			}
		}
		if realUID == want && !strings.HasPrefix(state, "Z") && !strings.HasPrefix(state, "X") {
			found = append(found, pid)
		}
	}
	return found, nil
}
