package harness

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

// Pi runs the Pi coding agent in print mode and reads its --mode json events.
// The task is the last argument, since Pi reads its message from the command
// line.
type Pi struct{}

func (Pi) Name() string { return "pi" }

func (Pi) Command(request Request) ([]string, string) {
	args := []string{"pi", "--print", "--mode", "json", "--no-session", "--append-system-prompt", request.System}
	if request.Model != "" {
		args = append(args, "--model", request.Model)
	}
	return append(args, "--", request.Prompt), ""
}

type piEvent struct {
	Type       string         `json:"type"`
	ToolCallID string         `json:"toolCallId"`
	ToolName   string         `json:"toolName"`
	Args       map[string]any `json:"args"`
	IsError    bool           `json:"isError"`
	Message    struct {
		Role    string `json:"role"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Usage struct {
			Input      int64 `json:"input"`
			Output     int64 `json:"output"`
			CacheRead  int64 `json:"cacheRead"`
			CacheWrite int64 `json:"cacheWrite"`
			Cost       struct {
				Total float64 `json:"total"`
			} `json:"cost"`
		} `json:"usage"`
		StopReason   string `json:"stopReason"`
		ErrorMessage string `json:"errorMessage"`
	} `json:"message"`
}

var piEvents = map[string]bool{"agent_start": true, "agent_end": true, "turn_start": true, "turn_end": true, "message_start": true, "message_update": true, "message_end": true, "tool_execution_start": true, "tool_execution_update": true, "tool_execution_end": true}

// Format copies Pi's JSON events from r to w as readable lines.
func (Pi) Format(r io.Reader, w io.Writer, cwd string) (*Usage, error) {
	return formatPi(r, w, cwd, time.Now)
}

func formatPi(r io.Reader, w io.Writer, cwd string, now func() time.Time) (*Usage, error) {
	var usage *Usage
	turns := 0
	calls := newToolLog(now)
	err := eachLine(r, w, cwd, func(line string) ([]string, bool) {
		var e piEvent
		if !strings.HasPrefix(line, "{") || json.Unmarshal([]byte(line), &e) != nil || !piEvents[e.Type] {
			return nil, false
		}
		switch e.Type {
		case "agent_start":
			return []string{"Pi started"}, true
		case "agent_end":
			return []string{fmt.Sprintf("Finished after %d turns", turns)}, true
		case "turn_end":
			turns++
		case "tool_execution_start":
			calls.begin(e.callID(), e.ToolName)
			return []string{ActionPrefix + piAction(e, cwd)}, true
		case "tool_execution_end":
			if !calls.end(e.callID(), e.IsError) {
				calls.instant(e.ToolName, e.IsError)
			}
			if e.IsError {
				return []string{"  failed: " + e.ToolName}, true
			}
		case "message_end":
			if e.Message.Role != "assistant" {
				return nil, true
			}
			u := e.Message.Usage
			if usage == nil {
				usage = &Usage{Input: tokens(0), Output: tokens(0)}
			}
			usage.Tokens += u.Input + u.Output + u.CacheRead + u.CacheWrite
			*usage.Input += u.Input + u.CacheRead + u.CacheWrite
			*usage.Output += u.Output
			usage.Cost += u.Cost.Total
			var lines []string
			for _, block := range e.Message.Content {
				if text := strings.TrimSpace(block.Text); block.Type == "text" && text != "" {
					lines = append(lines, text)
				}
			}
			if e.Message.StopReason == "error" && e.Message.ErrorMessage != "" {
				lines = append(lines, "Stopped: "+firstLine(e.Message.ErrorMessage, 200))
			}
			return lines, true
		}
		return nil, true
	})
	return calls.into(usage), err
}

// callID pairs a tool's start with its end. Pi names each call; without an id
// the tool's name pairs them.
func (e piEvent) callID() string {
	if e.ToolCallID != "" {
		return e.ToolCallID
	}
	return e.ToolName
}

func piAction(e piEvent, cwd string) string {
	text := func(key string) string {
		value, _ := e.Args[key].(string)
		return value
	}
	switch e.ToolName {
	case "bash":
		return "Run " + firstLine(text("command"), 160)
	case "read":
		return "Read " + relative(cwd, text("path"))
	case "edit":
		return "Edit " + relative(cwd, text("path"))
	case "write":
		return "Write " + relative(cwd, text("path"))
	case "grep":
		return "Search for " + firstLine(text("pattern"), 120)
	case "find", "ls":
		return "Find " + firstLine(text("pattern")+text("path"), 120)
	}
	return "Use " + e.ToolName
}
