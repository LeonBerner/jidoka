package runner

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

const handoffFD = 3

// handoffGrace bounds how long the runner waits for a hand-off after the
// step ended, in case something still holds the pipe open.
const handoffGrace = time.Second

// Only the merge step gets the write end, so no other step, and nothing an
// earlier step left running, can hand a pull request over.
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

func (h *handoff) environment() string {
	return contract.HandoffFDEnv + "=" + strconv.Itoa(handoffFD)
}

// Call ship after the step ends.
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
