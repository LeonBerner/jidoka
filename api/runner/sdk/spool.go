package sdk

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// spool is a run's events.jsonl, which its Executor appends to, and the
// events.jsonl.ack beside it. The .ack file holds the cursor and offset of the
// last batch that the control plane stored.
type spool struct {
	runID string
	path  string
	link  link
	// refused is set once the control plane refuses the run's events for
	// good. Sending them again cannot help, so none are sent after.
	refused atomic.Bool
}

func (d *daemon) spool(runID string) *spool {
	return &spool{runID: runID, path: spoolPath(d.dataDirectory, runID), link: d.link}
}

func runDirectory(dataDirectory, runID string) string {
	return filepath.Join(dataDirectory, "runs", runID)
}

func spoolPath(dataDirectory, runID string) string {
	return filepath.Join(runDirectory(dataDirectory, runID), "events.jsonl")
}

// flush sends the lines after the acknowledged offset. A torn last line is
// retried after the next write.
func (s *spool) flush(ctx context.Context) error {
	if s.refused.Load() {
		return nil
	}
	cursorPath := s.path + ".ack"
	type checkpoint struct {
		Cursor int64 `json:"cursor"`
		Offset int64 `json:"offset"`
	}
	var ack checkpoint
	if body, err := os.ReadFile(cursorPath); err == nil {
		if err = json.Unmarshal(body, &ack); err != nil {
			return fmt.Errorf("invalid event acknowledgment: %w", err)
		}
	}
	cursor, offset := ack.Cursor, ack.Offset
	if cursor < 0 || offset < 0 {
		return errors.New("invalid event acknowledgment")
	}
	file, err := os.Open(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if offset > info.Size() {
		return errors.New("event spool shorter than acknowledged offset")
	}
	if _, err = file.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	reader := bufio.NewReaderSize(file, 128<<10)
	readOffset, safeOffset, batchEnd := offset, offset, offset
	save := func(nextCursor, nextOffset int64) error {
		body, _ := json.Marshal(checkpoint{Cursor: nextCursor, Offset: nextOffset})
		if err := os.WriteFile(cursorPath+".tmp", body, 0o600); err != nil {
			return err
		}
		if err := os.Rename(cursorPath+".tmp", cursorPath); err != nil {
			return err
		}
		cursor, offset = nextCursor, nextOffset
		return nil
	}
	var batch []json.RawMessage
	bytes := 0
	send := func() error {
		if len(batch) == 0 {
			if safeOffset > offset {
				return save(cursor, safeOffset)
			}
			return nil
		}
		stored, err := s.link.sendEvents(ctx, s.runID, batch)
		if refusedForGood(err) {
			s.refused.Store(true)
		}
		if err != nil {
			return err
		}
		var last runnerv1.RunEvent
		_ = json.Unmarshal(batch[len(batch)-1], &last)
		if stored < last.Sequence {
			return errors.New("event acknowledgment behind sent batch")
		}
		if err := save(stored, batchEnd); err != nil {
			return err
		}
		safeOffset = batchEnd
		batch = nil
		bytes = 0
		return nil
	}
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return err
			}
			break
		}
		readOffset += int64(len(line))
		var event runnerv1.RunEvent
		if json.Unmarshal(line, &event) != nil {
			return errors.New("corrupt event spool")
		}
		if event.Sequence <= cursor {
			safeOffset = readOffset
			continue
		}
		if len(batch) >= runnerv1.MaxRunEventBatch || bytes+len(line) > runnerv1.MaxRunEventBatchBytes/2 {
			if err = send(); err != nil {
				return err
			}
		}
		batch = append(batch, json.RawMessage(line))
		bytes += len(line)
		batchEnd = readOffset
	}
	return send()
}

// stream flushes every interval while a run is live, each flush for at most
// timeout. The returned function stops further ticks and waits for any
// in-flight flush to finish, so an acknowledged batch is checkpointed before
// the final flush runs.
func (s *spool) stream(ctx context.Context, interval, timeout time.Duration) func() {
	stop := make(chan struct{})
	finished := make(chan struct{})
	var once sync.Once
	go func() {
		defer close(finished)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-stop:
				return
			case <-ticker.C:
				select {
				case <-ctx.Done():
					return
				case <-stop:
					return
				default:
				}
				call, cancel := context.WithTimeout(ctx, timeout)
				_ = s.flush(call)
				cancel()
			}
		}
	}()
	return func() {
		once.Do(func() { close(stop) })
		<-finished
	}
}
