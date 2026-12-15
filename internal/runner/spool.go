package runner

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
)

// MaxEventLineBytes bounds one line of a run's event log.
const MaxEventLineBytes = 1 << 20

// Spool appends the events a run's sandbox writes to the run's events.jsonl,
// which the runner SDK sends to the control plane. It keeps a line only when
// it is a whole line of JSON whose sequence follows the last one kept, because
// the control plane refuses a gap for good and the SDK stops at a line that is
// not JSON. A step can write into its event log, so every connector writes
// through a Spool. A line the stream lost leaves the spool behind, and CatchUp
// fills it from the whole event log.
type Spool struct {
	file      *os.File
	lineLimit int
	fileLimit int64
	written   int64
	// last is the sequence of the last event kept.
	last int64
	// partial is a line the stream has not ended yet.
	partial []byte
	// skip drops the bytes up to the next newline: a new stream can start in
	// the middle of a line.
	skip bool
	// behind says an event was lost and CatchUp can still bring it.
	behind bool
	// full says the spool reached a limit and takes no more.
	full bool
}

// OpenSpool opens the spool at path, a run's events.jsonl, for appending.
func OpenSpool(path string) (*Spool, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	return &Spool{file: file, lineLimit: MaxEventLineBytes, fileLimit: MaxEventLogBytes}, nil
}

// Write takes the next bytes of the stream and appends the events they end.
// It takes every byte, so it never fails.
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

// Restart drops a line a broken stream left unfinished.
func (s *Spool) Restart() {
	s.partial, s.skip, s.behind = nil, true, true
}

// Behind says an event was lost, so CatchUp may bring more.
func (s *Spool) Behind() bool { return s.behind }

// CatchUp appends the events of log, the whole event log in the sandbox, that
// follow the last event kept.
func (s *Spool) CatchUp(log []byte) {
	s.behind = false
	var batch []byte
	for line := range bytes.Lines(log) {
		if line[len(line)-1] != '\n' {
			break
		}
		batch = s.keep(batch, line)
	}
	s.append(batch)
}

// keep adds line to batch when it is the next event and fits.
func (s *Spool) keep(batch, line []byte) []byte {
	if s.full {
		return batch
	}
	var event struct {
		Sequence int64 `json:"sequence"`
	}
	if len(line) > s.lineLimit || json.Unmarshal(line, &event) != nil || event.Sequence <= s.last {
		return batch
	}
	if event.Sequence > s.last+1 {
		s.behind = true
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

// Close closes the spool's file.
func (s *Spool) Close() { _ = s.file.Close() }
