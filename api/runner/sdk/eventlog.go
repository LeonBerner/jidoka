package sdk

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// EventLog appends a run's events to its spool, from where Run sends them.
// It is safe to append from several goroutines.
type EventLog struct {
	mu       sync.Mutex
	file     *os.File
	sequence int64
}

// OpenEventLog creates the spool of a run under the DataDirectory that Run
// was given.
func OpenEventLog(dataDirectory, runID string) (*EventLog, error) {
	if !runnerv1.ValidRunID(runID) {
		return nil, fmt.Errorf("invalid run ID %q", runID)
	}
	if err := os.MkdirAll(runDirectory(dataDirectory, runID), 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(spoolPath(dataDirectory, runID), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	return &EventLog{file: file}, nil
}

// Append writes an event, numbered after the last and stamped with the time.
func (l *EventLog) Append(event runnerv1.RunEvent) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	event.Sequence = l.sequence + 1
	event.Time = time.Now().UTC().Format(time.RFC3339Nano)
	line, err := json.Marshal(event)
	if err != nil {
		return err
	}
	if _, err := l.file.Write(append(line, '\n')); err != nil {
		return err
	}
	l.sequence = event.Sequence
	return nil
}

func (l *EventLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.file.Close()
}
