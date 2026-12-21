package runner

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// The runner asks the kernel itself and starts no ps, so no signal can stop the scan.
func processTable() ([]processEntry, error) {
	processes, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, fmt.Errorf("read kern.proc.all: %w", err)
	}
	table := make([]processEntry, 0, len(processes))
	for _, process := range processes {
		table = append(table, processEntry{int(process.Proc.P_pid), int(process.Eproc.Ppid), int(process.Eproc.Pgid)})
	}
	return table, nil
}
