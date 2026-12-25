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
	"github.com/LeonBerner/jidoka/internal/apicall"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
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

func (a runAPI) ListRunEvents(ctx context.Context, request *connect.Request[jidokav1.ListRunEventsRequest]) (*connect.Response[jidokav1.ListRunEventsResponse], error) {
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
	msg := request.Msg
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
	run, err := a.callers.ReadableRun(ctx, msg.GetRunId())
	if err != nil {
		return nil, err
	}
	step, err := a.store.StepAt(ctx, run.ID, after)
	if err != nil {
		return nil, apicall.Error(err)
	}
	reader := outputReader{filter: strings.TrimSpace(msg.GetStep()), step: step, budget: budget, cursor: after}
	for page := range maxOutputPages {
		events, err := a.store.RunEvents(ctx, run.ID, reader.cursor)
		if err != nil {
			return nil, apicall.Error(err)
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

type outputReader struct {
	filter string
	budget int
	step   string
	cursor int64

	text      strings.Builder
	steps     []*jidokav1.StepOutput
	hasMore   bool
	truncated bool
}

func (r *outputReader) read(raw []json.RawMessage) bool {
	for index, line := range raw {
		var event runnerv1.RunEvent
		if json.Unmarshal(line, &event) != nil {
			continue
		}
		if name, ok := jobstore.EventStepName(event); ok {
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
				r.hasMore = true
				return true
			}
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
	run, err := a.callers.ReadableRun(ctx, request.Msg.GetRunId())
	if err != nil {
		return nil, err
	}
	patch, err := a.store.RunPatch(ctx, run.ID)
	if err != nil {
		return nil, apicall.Error(err)
	}
	return connect.NewResponse(&jidokav1.GetRunPatchResponse{Patch: patch, FileName: patchName(run.JobID)}), nil
}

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
