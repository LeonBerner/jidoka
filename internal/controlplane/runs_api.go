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
)

// runAPI serves jidoka.v1.RunService.
type runAPI struct{ server *Server }

func (a runAPI) ListRunEvents(ctx context.Context, request *connect.Request[jidokav1.ListRunEventsRequest]) (*connect.Response[jidokav1.ListRunEventsResponse], error) {
	s := a.server
	id, after := request.Msg.GetRunId(), request.Msg.GetAfterCursor()
	if after < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("after_cursor must not be negative"))
	}
	if _, err := s.store.Run(ctx, id); err != nil {
		return nil, apiError(err)
	}
	page, err := s.store.RunEvents(ctx, id, after)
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

func (a runAPI) GetRunPatch(ctx context.Context, request *connect.Request[jidokav1.GetRunPatchRequest]) (*connect.Response[jidokav1.GetRunPatchResponse], error) {
	s := a.server
	run, err := s.store.Run(ctx, request.Msg.GetRunId())
	if err != nil {
		return nil, apiError(err)
	}
	patch, err := s.store.RunPatch(ctx, run.ID)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.GetRunPatchResponse{Patch: patch, FileName: patchName(run.TicketID)}), nil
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
func patchName(ticketID string) string {
	safe := strings.Map(func(r rune) rune {
		if r == '_' || r == '-' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, ticketID)
	if safe == "" {
		safe = "change"
	}
	return safe + ".patch"
}
