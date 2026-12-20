package runner

import (
	"bytes"
	"errors"
	"io"
	"os"
	"sync"
	"time"
)

const tailInterval = 100 * time.Millisecond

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
		info, err := file.Stat()
		if err != nil || info.Size() <= offset {
			return
		}
		body := make([]byte, min(info.Size(), limit)-offset)
		read, err := file.ReadAt(body, offset)
		if err != nil && !errors.Is(err, io.EOF) {
			return
		}
		body = body[:read]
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
