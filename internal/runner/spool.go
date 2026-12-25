package runner

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
)

const MaxEventLineBytes = 1 << 20

// The control plane refuses a gap in the sequence for good, and the SDK stops at
// a line that is not JSON. A step can write into its event log, so every
// connector writes through a Spool.
type Spool struct {
	file      *os.File
	lineLimit int
	fileLimit int64
	written   int64
	last      int64
	partial   []byte
	// skip drops the rest of a line that is too long.
	skip bool
	full bool
}

// EventsPath is the event log of a run, in the runner's own data directory and
// in the one a container has.
func EventsPath(dataDirectory, runID string) string {
	return filepath.Join(dataDirectory, "runs", runID, "events.jsonl")
}

func OpenSpool(dataDirectory, runID string) (*Spool, error) {
	path := EventsPath(dataDirectory, runID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	return &Spool{file: file, lineLimit: MaxEventLineBytes, fileLimit: MaxEventLogBytes}, nil
}

func (s *Spool) Write(p []byte) (int, error) {
	taken := len(p)
	batch := make([]byte, 0, len(p))
	for len(p) > 0 {
		newline := bytes.IndexByte(p, '\n')
		if newline < 0 {
			if !s.skip {
				s.partial = append(s.partial, p...)
			}
			if len(s.partial) > s.lineLimit {
				s.partial, s.skip = nil, true
			}
			break
		}
		line := p[:newline+1]
		p = p[newline+1:]
		if s.skip {
			s.skip = false
			continue
		}
		if len(s.partial) > 0 {
			line = append(s.partial, line...)
			s.partial = nil
		}
		batch = s.keep(batch, line)
	}
	s.append(batch)
	return taken, nil
}

func (s *Spool) keep(batch, line []byte) []byte {
	if s.full {
		return batch
	}
	var event struct {
		Sequence int64 `json:"sequence"`
	}
	if len(line) > s.lineLimit || json.Unmarshal(line, &event) != nil || event.Sequence != s.last+1 {
		return batch
	}
	if s.written+int64(len(batch)+len(line)) > s.fileLimit {
		s.full = true
		return batch
	}
	s.last = event.Sequence
	return append(batch, line...)
}

func (s *Spool) append(batch []byte) {
	if len(batch) == 0 {
		return
	}
	written, err := s.file.Write(batch)
	s.written += int64(written)
	if err != nil {
		s.full = true
	}
}

func (s *Spool) Close() { _ = s.file.Close() }
