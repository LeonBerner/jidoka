package runner

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// handoffFD is the descriptor a merge step's processes find the hand-off on:
// the first one after stdin, stdout and stderr.
const handoffFD = 3

// handoffGrace bounds how long the runner waits for a hand-off after the
// step ended, in case something still holds the pipe open.
const handoffGrace = time.Second

// handoff is the pipe on which a merge step's jidoka merge hands the pull
// request to the runner. Only that step gets its write end, so no other step,
// and nothing an earlier step left running, can hand a pull request over.
type handoff struct {
	reader, writer *os.File
	body           chan []byte
}

func openHandoff() (*handoff, error) {
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	h := &handoff{reader: reader, writer: writer, body: make(chan []byte, 1)}
	go func() {
		body, _ := io.ReadAll(io.LimitReader(reader, maxControlFile+1))
		h.body <- body
	}()
	return h, nil
}

// environment tells jidoka merge where to write.
func (h *handoff) environment() string {
	return runnerv1.HandoffFDEnv + "=" + strconv.Itoa(handoffFD)
}

// ship closes the pipe and returns what the step handed over, or nil when it
// handed over nothing valid. Call it once the step has ended.
func (h *handoff) ship() *runnerv1.Ship {
	_ = h.writer.Close()
	_ = h.reader.SetReadDeadline(time.Now().Add(handoffGrace))
	body := <-h.body
	_ = h.reader.Close()
	if len(body) == 0 || len(body) > maxControlFile {
		return nil
	}
	// Only one Ship, and only its own fields, so nothing that wrote around
	// jidoka merge's own object can add fields that win over it.
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var handed runnerv1.Ship
	var rest json.RawMessage
	if decoder.Decode(&handed) != nil || decoder.Decode(&rest) != io.EOF {
		return nil
	}
	return &handed
}
