package runner

import (
	"bytes"
	"io"
	"os"
	"sync"
	"time"
)

// tailInterval is how often TailLines looks for new lines.
const tailInterval = 100 * time.Millisecond

// TailLines copies each whole line of a growing event log to out as it
// appears. open opens the log afresh each time, so a log that is not there yet
// or cannot be read is tried again. It reads at most MaxEventLogBytes and one
// more line, and gives up at a line longer than MaxEventLineBytes that has not
// ended, since no event after it can follow it. The function it returns stops
// the copy once it has copied what is left.
func TailLines(open func() (*os.File, error), out io.Writer) (stop func()) {
	const limit = MaxEventLogBytes + MaxEventLineBytes
	var offset int64
	copyNew := func() {
		if offset >= limit {
			return
		}
		file, err := open()
		if err != nil {
			return
		}
		defer file.Close()
		if _, err := file.Seek(offset, io.SeekStart); err != nil {
			return
		}
		body, err := io.ReadAll(io.LimitReader(file, limit-offset))
		if err != nil {
			return
		}
		whole := bytes.LastIndexByte(body, '\n') + 1
		if whole == 0 && len(body) > MaxEventLineBytes {
			offset = limit
			return
		}
		if whole > 0 {
			_, _ = out.Write(body[:whole])
			offset += int64(whole)
		}
	}
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(tailInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				copyNew()
				return
			case <-ticker.C:
				copyNew()
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() { close(done) })
		<-stopped
	}
}
