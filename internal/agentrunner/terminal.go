package agentrunner

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/sys/unix"
)

func hideInput(terminal *os.File) (restore func(), err error) {
	descriptor := int(terminal.Fd())
	before, err := unix.IoctlGetTermios(descriptor, getTermios)
	if err != nil {
		return nil, err
	}
	hidden := *before
	// Without ICANON a line can be longer than the limit of a terminal.
	hidden.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON
	hidden.Cc[unix.VMIN], hidden.Cc[unix.VTIME] = 1, 0
	if err := unix.IoctlSetTermios(descriptor, setTermios, &hidden); err != nil {
		return nil, err
	}
	return func() { _ = unix.IoctlSetTermios(descriptor, setTermios, before) }, nil
}

// On macOS, the sandbox opens every terminal of the user to a step.
func terminalDevices(terminal *os.File) ([]string, error) {
	devices := []string{"/dev/tty"}
	if runtime.GOOS != "darwin" {
		return devices, nil
	}
	var own unix.Stat_t
	if err := unix.Fstat(int(terminal.Fd()), &own); err != nil {
		return nil, err
	}
	found, err := filepath.Glob("/dev/ttys*")
	if err != nil {
		return nil, err
	}
	for _, path := range found {
		var each unix.Stat_t
		if unix.Stat(path, &each) == nil && each.Rdev == own.Rdev {
			return append(devices, path), nil
		}
	}
	return nil, errors.New("the terminal of the run has no device")
}
