//go:build unix

package splittest

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// takeSlot waits for one of the machine's n slots and holds it until release. go test runs
// several packages at once, and each splits its tests. So the slots keep the processes of all
// of them to n. More processes only slow every test down, and fail those that wait for a
// deadline.
func takeSlot(n int) (release func()) {
	directory := filepath.Join(os.TempDir(), "jidoka-splittest-slots")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return func() {}
	}
	for {
		for i := range n {
			file, err := os.OpenFile(filepath.Join(directory, strconv.Itoa(i)), os.O_CREATE|os.O_RDWR, 0o600)
			if err != nil {
				return func() {}
			}
			if syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
				return func() { _ = file.Close() }
			}
			_ = file.Close()
		}
		time.Sleep(20 * time.Millisecond)
	}
}
