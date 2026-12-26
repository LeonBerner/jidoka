package controlplane

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/apicall"
	jobstore "github.com/LeonBerner/tsune/internal/jobs/store"
)

const (
	defaultOutputBytes = 32 << 10
	maxOutputBytes     = 128 << 10
	maxOutputPages     = 64
)

type runAPI struct {
	callers apicall.Callers
	store   *jobstore.Store
}

func (a runAPI) ListRunEvents(ctx context.Context, request *connect.Request[tsunev1.ListRunEventsRequest]) (*connect.Response[tsunev1.ListRunEventsResponse], error) {
	id, after := request.Msg.GetRunId(), request.Msg.GetAfterCursor()
	if after < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("after_cursor must not be negative"))
	}
	if _, err := a.callers.ReadableRun(ctx, id); err != nil {
		return nil, err
	}
	page, err := a.store.RunEvents(ctx, id, after)
	if err != nil {
		return nil, apicall.Error(err)
	}
	response := &tsunev1.ListRunEventsResponse{NextCursor: page.Cursor}
	for _, raw := range page.Events {
		var event runnerv1.RunEvent
		if err := json.Unmarshal(raw, &event); err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("read event of run %s: %w", id, err))
		}
		response.Events = append(response.Events, runEventMessage(event))
	}
	return connect.NewResponse(response), nil
}

func (a runAPI) GetRunOutput(ctx context.Context, request *connect.Request[tsunev1.GetRunOutputRequest]) (*connect.Response[tsunev1.GetRunOutputResponse], error) {
	msg := request.Msg
	after := msg.GetAfterCursor()
	if after < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("after_cursor must not be negative"))
	}
	full := int(msg.GetMaxBytes())
	firstLimit := full
	if full == 0 {
		full, firstLimit = defaultOutputBytes, maxOutputBytes
	}
	if full < 1 || full > maxOutputBytes {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("max_bytes must be from 1 to %d, or 0 for the default", maxOutputBytes))
	}
	run, err := a.callers.ReadableRun(ctx, msg.GetRunId())
	if err != nil {
		return nil, err
	}
	from := max(after-(utf8.UTFMax-1), 0)
	step, err := a.store.StepAt(ctx, run.ID, from)
	if err != nil {
		return nil, apicall.Error(err)
	}
	reader := outputReader{filter: strings.TrimSpace(msg.GetStep()), step: step, full: full, firstLimit: firstLimit, after: after, cursor: after}
	for page := range maxOutputPages {
		events, err := a.store.RunEvents(ctx, run.ID, from)
		if err != nil {
			return nil, apicall.Error(err)
		}
		from = events.Cursor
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
	return connect.NewResponse(&tsunev1.GetRunOutputResponse{
		RunState:   runStates.value(run.Status, tsunev1.RunState_RUN_STATE_UNSPECIFIED),
		Output:     reader.text.String(),
		Steps:      reader.steps,
		NextCursor: reader.cursor,
		HasMore:    reader.hasMore,
		Truncated:  reader.truncated,
	}), nil
}

type outputReader struct {
	filter     string
	full       int
	firstLimit int
	after      int64
	step       string
	cursor     int64
	unfinished string

	text      strings.Builder
	steps     []*tsunev1.StepOutput
	hasMore   bool
	truncated bool
}

// An event up to after gives only its step and an unfinished character, because
// an earlier page has its text.
func (r *outputReader) read(raw []json.RawMessage) bool {
	for index, line := range raw {
		var event runnerv1.RunEvent
		if json.Unmarshal(line, &event) != nil {
			continue
		}
		printed := outputText(event)
		if r.filter != "" && r.step != r.filter {
			printed = ""
		}
		chunk, unfinished := r.unfinished+printed, ""
		if printed != "" {
			chunk, unfinished = cutUnfinished(chunk)
		}
		if event.Sequence > r.after {
			chunk = strings.ToValidUTF8(chunk, "\uFFFD")
			if chunk != "" && r.text.Len() > 0 && r.text.Len()+len(chunk) > r.full {
				r.hasMore = true
				return true
			}
			r.add(truncateUTF8(chunk, r.firstLimit))
			r.cursor = event.Sequence
			if len(chunk) > r.firstLimit {
				r.truncated = true
				r.hasMore = index < len(raw)-1 || len(raw) == runnerv1.MaxRunEventBatch
				return true
			}
		}
		r.unfinished = unfinished
		if name, ok := jobstore.EventStepName(event); ok {
			r.step = name
		}
	}
	return false
}

func cutUnfinished(text string) (whole, unfinished string) {
	for start := max(len(text)-(utf8.UTFMax-1), 0); start < len(text); start++ {
		if !utf8.FullRuneInString(text[start:]) {
			return text[:start], text[start:]
		}
	}
	return text, ""
}

func (r *outputReader) add(text string) {
	r.text.WriteString(text)
	if text == "" || r.step == "" {
		return
	}
	if len(r.steps) == 0 || r.steps[len(r.steps)-1].Name != r.step {
		r.steps = append(r.steps, &tsunev1.StepOutput{Name: r.step})
	}
	r.steps[len(r.steps)-1].Output += text
}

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

func (a runAPI) GetRunPatch(ctx context.Context, request *connect.Request[tsunev1.GetRunPatchRequest]) (*connect.Response[tsunev1.GetRunPatchResponse], error) {
	run, err := a.callers.ReadableRun(ctx, request.Msg.GetRunId())
	if err != nil {
		return nil, err
	}
	patch, err := a.store.RunPatch(ctx, run.ID)
	if err != nil {
		return nil, apicall.Error(err)
	}
	return connect.NewResponse(&tsunev1.GetRunPatchResponse{Patch: patch, FileName: patchName(run.JobID)}), nil
}

func runEventMessage(event runnerv1.RunEvent) *tsunev1.RunEvent {
	message := &tsunev1.RunEvent{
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
