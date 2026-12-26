package terminaltest

import (
	"bytes"
	"unsafe"

	"golang.org/x/sys/unix"
)

func unlock(screen int) (name string, err error) {
	for _, request := range []uint{unix.TIOCPTYGRANT, unix.TIOCPTYUNLK} {
		if err := unix.IoctlSetInt(screen, request, 0); err != nil {
			return "", err
		}
	}
	var path [128]byte
	//lint:ignore SA1019 x/sys/unix has no wrapper that returns the name of a terminal.
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(screen), unix.TIOCPTYGNAME, uintptr(unsafe.Pointer(&path[0]))); errno != 0 {
		return "", errno
	}
	return string(path[:bytes.IndexByte(path[:], 0)]), nil
}
