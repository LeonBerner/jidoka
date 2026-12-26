package cli

import (
	"os"

	"golang.org/x/sys/unix"
)

func discardInput(terminal *os.File) error {
	return unix.IoctlSetPointerInt(int(terminal.Fd()), unix.TIOCFLUSH, unix.TCIFLUSH)
}
