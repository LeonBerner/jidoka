package cli

import (
	"testing"

	"golang.org/x/sys/unix"
)

func setTerminalSize(t *testing.T, terminal uintptr, size terminalSize) {
	t.Helper()
	if err := unix.IoctlSetWinsize(int(terminal), unix.TIOCSWINSZ, &unix.Winsize{Col: size.columns, Row: size.rows}); err != nil {
		t.Fatal(err)
	}
}
