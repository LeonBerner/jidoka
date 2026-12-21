package runner

import (
	"fmt"
	"os"
	"syscall"
)

func withLowerPriority(args []string) []string { return args }

// SysProcAttr has no field for the niceness, so it is set just after the start.
func lowerPriority(process *os.Process) error {
	if err := syscall.Setpriority(syscall.PRIO_PGRP, process.Pid, stepNiceness); err != nil {
		return fmt.Errorf("set niceness %d: %w", stepNiceness, err)
	}
	return nil
}
