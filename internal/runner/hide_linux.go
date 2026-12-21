package runner

import "golang.org/x/sys/unix"

// HideFromSteps makes the calling process one that a process of the same user
// cannot trace, and whose memory, descriptors and environment it cannot read
// through /proc. A step keeps its own: exec makes each program dumpable again.
func HideFromSteps() error {
	return unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
}
