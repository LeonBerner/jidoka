package controlplane

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

const (
	defaultOutputBytes = 32 << 10
	maxOutputBytes     = 128 << 10
	// maxOutputPages bounds how many pages of events one GetRunOutput call reads
	// while it looks for output, so a run of silent events cannot hold the call.
	maxOutputPages = 64
)

// runAPI serves jidoka.v1.RunService.
type runAPI struct{ server *Server }

func (a runAPI) ListRunEvents(ctx context.Context, request *connect.Request[jidokav1.ListRunEventsRequest]) (*connect.Response[jidokav1.ListRunEventsResponse], error) {
	s := a.server
	id, after := request.Msg.GetRunId(), request.Msg.GetAfterCursor()
	if after < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("after_cursor must not be negative"))
	}
	if _, err := s.runs.Get(ctx, id); err != nil {
		return nil, lookupError("run", id, err)
	}
	page, err := s.runs.Events(ctx, id, after)
	if err != nil {
		return nil, apiError(err)
	}
	response := &jidokav1.ListRunEventsResponse{NextCursor: page.Cursor}
	for _, raw := range page.Events {
		var event runnerv1.RunEvent
		if err := json.Unmarshal(raw, &event); err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("read event of run %s: %w", id, err))
		}
		response.Events = append(response.Events, runEventMessage(event))
	}
	return connect.NewResponse(response), nil
}

func (a runAPI) GetRunOutput(ctx context.Context, request *connect.Request[jidokav1.GetRunOutputRequest]) (*connect.Response[jidokav1.GetRunOutputResponse], error) {
	s, msg := a.server, request.Msg
	after := msg.GetAfterCursor()
	if after < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("after_cursor must not be negative"))
	}
	budget := int(msg.GetMaxBytes())
	if budget == 0 {
		budget = defaultOutputBytes
	}
	if budget < 1 || budget > maxOutputBytes {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("max_bytes must be from 1 to %d, or 0 for the default", maxOutputBytes))
	}
	run, err := s.runs.Get(ctx, msg.GetRunId())
	if err != nil {
		return nil, lookupError("run", msg.GetRunId(), err)
	}
	step, err := s.runs.StepAt(ctx, run.ID, after)
	if err != nil {
		return nil, apiError(err)
	}
	reader := outputReader{filter: strings.TrimSpace(msg.GetStep()), step: step, budget: budget, cursor: after}
	for page := range maxOutputPages {
		events, err := s.runs.Events(ctx, run.ID, reader.cursor)
		if err != nil {
			return nil, apiError(err)
		}
		if reader.read(events.Events) {
			break
		}
		if len(events.Events) < runnerv1.MaxRunEventBatch {
			break
		}
		if page == maxOutputPages-1 {
			reader.hasMore = true
		}
	}
	return connect.NewResponse(&jidokav1.GetRunOutputResponse{
		RunState:   runStates.value(run.Status, jidokav1.RunState_RUN_STATE_UNSPECIFIED),
		Output:     reader.text.String(),
		Steps:      reader.steps,
		NextCursor: reader.cursor,
		HasMore:    reader.hasMore,
		Truncated:  reader.truncated,
	}), nil
}

// outputReader gathers the text a run printed from its events, up to a budget
// of bytes, and remembers where it stopped.
type outputReader struct {
	filter string // the step to keep, or "" for every step
	budget int
	step   string // the step the events being read belong to
	cursor int64  // the sequence of the last event read

	text      strings.Builder
	steps     []*jidokav1.StepOutput
	hasMore   bool
	truncated bool
}

// read takes the text of one page of events. It reports true when the budget is
// spent and the caller should stop reading.
func (r *outputReader) read(raw []json.RawMessage) bool {
	for index, line := range raw {
		var event runnerv1.RunEvent
		if json.Unmarshal(line, &event) != nil {
			continue
		}
		if name, ok := runstore.EventStepName(event); ok {
			r.step, r.cursor = name, event.Sequence
			continue
		}
		chunk := outputText(event)
		if chunk == "" || (r.filter != "" && r.step != r.filter) {
			r.cursor = event.Sequence
			continue
		}
		if r.text.Len()+len(chunk) > r.budget {
			if r.text.Len() > 0 {
				// The event stays unread, for the next page to start with.
				r.hasMore = true
				return true
			}
			// One event is longer than the budget. Keep what fits of it.
			r.add(truncateUTF8(chunk, r.budget))
			r.cursor = event.Sequence
			r.truncated = true
			r.hasMore = index < len(raw)-1 || len(raw) == runnerv1.MaxRunEventBatch
			return true
		}
		r.add(chunk)
		r.cursor = event.Sequence
	}
	return false
}

func (r *outputReader) add(text string) {
	r.text.WriteString(text)
	if r.step == "" {
		return
	}
	if len(r.steps) == 0 || r.steps[len(r.steps)-1].Name != r.step {
		r.steps = append(r.steps, &jidokav1.StepOutput{Name: r.step})
	}
	r.steps[len(r.steps)-1].Output += text
}

// outputText is the text an event printed, or "" for an event that printed none.
func outputText(event runnerv1.RunEvent) string {
	switch event.Type {
	case "process.output":
		if event.Encoding == "base64" {
			if decoded, err := base64.StdEncoding.DecodeString(event.Data); err == nil {
				return string(decoded)
			}
		}
	case "process.output_truncated":
		if event.Message != "" {
			return "\n[" + event.Message + "]\n"
		}
	}
	return ""
}

func (a runAPI) GetRunPatch(ctx context.Context, request *connect.Request[jidokav1.GetRunPatchRequest]) (*connect.Response[jidokav1.GetRunPatchResponse], error) {
	s := a.server
	run, err := s.runs.Get(ctx, request.Msg.GetRunId())
	if err != nil {
		return nil, lookupError("run", request.Msg.GetRunId(), err)
	}
	patch, err := s.runs.Patch(ctx, run.ID)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.GetRunPatchResponse{Patch: patch, FileName: patchName(run.JobID)}), nil
}

// runEventMessage is an event as the contract sends it. The runner sends the
// bytes of process output as base64 text and says so in the event's encoding.
func runEventMessage(event runnerv1.RunEvent) *jidokav1.RunEvent {
	message := &jidokav1.RunEvent{
		Sequence: event.Sequence,
		Type:     event.Type,
		Stream:   event.Stream,
		Message:  event.Message,
	}
	if at, err := time.Parse(time.RFC3339Nano, event.Time); err == nil {
		message.Time = timestamp(at)
	}
	if event.Encoding == "base64" {
		if data, err := base64.StdEncoding.DecodeString(event.Data); err == nil {
			message.Data = data
		}
	} else if event.Data != "" {
		message.Data = []byte(event.Data)
	}
	return message
}

// patchName names a job's patch file after the job, keeping only characters
// that are safe in a header and a file name.
func patchName(jobID string) string {
	safe := strings.Map(func(r rune) rune {
		if r == '_' || r == '-' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, jobID)
	if safe == "" {
		safe = "change"
	}
	return safe + ".patch"
}
