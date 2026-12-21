package runner

import (
	"os"
	"strconv"
	"syscall"
)

// On macOS a niceness set from outside is lost when it lands during the exec of
// the step. So the step sets its own through nice, before the exec. Nice adds to
// the niceness of the runner, which a step inherits.
func withLowerPriority(args []string) []string {
	current, err := syscall.Getpriority(syscall.PRIO_PROCESS, 0)
	if err != nil || current >= stepNiceness {
		return args
	}
	return append([]string{"/usr/bin/nice", "-n", strconv.Itoa(stepNiceness - current)}, args...)
}

func lowerPriority(*os.Process) error { return nil }
