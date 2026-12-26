package cli

import (
	"io"

	"github.com/mattn/go-isatty"
	"golang.org/x/sys/unix"
)

const usualColumns = 80

func isTerminal(stream any) bool {
	file, ok := stream.(interface{ Fd() uintptr })
	return ok && isatty.IsTerminal(file.Fd())
}

// terminalColumns is 0 for a pipe, and the default for a terminal that does not say how wide it is.
func terminalColumns(out io.Writer, byDefault int) int {
	if !isTerminal(out) {
		return 0
	}
	file := out.(interface{ Fd() uintptr })
	size, err := unix.IoctlGetWinsize(int(file.Fd()), unix.TIOCGWINSZ)
	if err != nil || size.Col == 0 {
		return byDefault
	}
	return int(size.Col)
}
