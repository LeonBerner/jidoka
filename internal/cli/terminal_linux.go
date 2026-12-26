package cli

import (
	"os"

	"golang.org/x/sys/unix"
)

func discardInput(terminal *os.File) error {
	return unix.IoctlSetInt(int(terminal.Fd()), unix.TCFLSH, unix.TCIFLUSH)
}
