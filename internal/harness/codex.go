package harness

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// Codex runs OpenAI's Codex CLI with codex exec and reads its --json events.
// Codex has no separate system prompt, so the instructions come first in the
// message, then the task.
type Codex struct{}

func (Codex) Command(request Request) ([]string, string) {
	args := []string{"codex", "exec", "--json", "--skip-git-repo-check", "--dangerously-bypass-approvals-and-sandbox"}
	if request.Model != "" {
		args = append(args, "--model", request.Model)
	}
	if request.Effort != "" {
		args = append(args, "-c", "model_reasoning_effort="+request.Effort)
	}
	args = append(args, "-")
	return args, request.System + "\n\n# The task\n\n" + request.Prompt
}

type codexEvent struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Item    struct {
		ID       string `json:"id"`
		Type     string `json:"type"`
		Text     string `json:"text"`
		Command  string `json:"command"`
		ExitCode *int   `json:"exit_code"`
		Status   string `json:"status"`
		Query    string `json:"query"`
		Changes  []struct {
			Path string `json:"path"`
			Kind string `json:"kind"`
		} `json:"changes"`
		Server string `json:"server"`
		Tool   string `json:"tool"`
		// What a call sent and got back, which only repeats.go reads.
		AggregatedOutput string          `json:"aggregated_output"`
		Arguments        json.RawMessage `json:"arguments"`
		Result           json.RawMessage `json:"result"`
		Error            json.RawMessage `json:"error"`
	} `json:"item"`
	Usage struct {
		Input       int64 `json:"input_tokens"`
		CachedInput int64 `json:"cached_input_tokens"`
		Output      int64 `json:"output_tokens"`
	} `json:"usage"`
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
}

var codexEvents = map[string]bool{"thread.started": true, "turn.started": true, "turn.completed": true, "turn.failed": true, "item.started": true, "item.updated": true, "item.completed": true, "error": true}

// Codex reports tokens but not cost, so the usage has no cost until
// jidoka agent prices it.
func (Codex) Format(r io.Reader, w io.Writer, cwd string, meter Meter) (*Usage, error) {
	return formatCodex(r, w, cwd, meter, time.Now)
}

// codexToolName names a tool call item, or returns "" for an item that is not
// one. A tool in an MCP server is named as Claude Code names it.
func codexToolName(e codexEvent) string {
	switch e.Item.Type {
	case "command_execution", "file_change", "web_search":
		return e.Item.Type
	case "mcp_tool_call":
		return "mcp__" + e.Item.Server + "__" + e.Item.Tool
	}
	return ""
}

// codexCall is what a tool call item sent and got back, to find repeated
// calls. Codex reports no result of a file change or a web search, so their
// result is nil.
func codexCall(e codexEvent) (input, result any) {
	switch e.Item.Type {
	case "command_execution":
		return e.Item.Command, []any{e.Item.AggregatedOutput, e.Item.ExitCode}
	case "mcp_tool_call":
		return e.Item.Arguments, []any{e.Item.Result, e.Item.Error}
	}
	return nil, nil
}

func formatCodex(r io.Reader, w io.Writer, cwd string, meter Meter, now func() time.Time) (*Usage, error) {
	var usage *Usage
	// limit is a usage limit Codex said stopped the turn. exec --json drops its
	// reset time, so it comes from the message.
	var limit *runnerv1.UsageLimit
	turns := 0
	calls := newToolLog(now)
	err := eachLine(r, w, cwd, calls.noting(func(line string) ([]string, bool) {
		var e codexEvent
		if !strings.HasPrefix(line, "{") || json.Unmarshal([]byte(line), &e) != nil || !codexEvents[e.Type] {
			return nil, false
		}
		if name := codexToolName(e); name != "" {
			switch e.Type {
			case "item.started":
				input, _ := codexCall(e)
				calls.begin(e.Item.ID, name, input)
			case "item.completed":
				failed := e.Item.Status == "failed" || e.Item.ExitCode != nil && *e.Item.ExitCode != 0
				input, result := codexCall(e)
				if !calls.end(e.Item.ID, failed, result) {
					calls.instant(name, failed, input, result)
				}
			}
		}
		switch e.Type {
		case "thread.started":
			return []string{startLine(title("codex"), "")}, true
		case "turn.completed":
			turns++
			limit = nil
			if usage == nil {
				usage = &Usage{CostUnknown: true, Input: tokens(0), CachedInput: tokens(0), Output: tokens(0)}
			}
			usage.Tokens += e.Usage.Input + e.Usage.Output
			// Codex counts cached tokens within its input tokens.
			*usage.Input += e.Usage.Input
			*usage.CachedInput += e.Usage.CachedInput
			metered(meter, usage)
			*usage.Output += e.Usage.Output
			return []string{fmt.Sprintf("Finished turn %d", turns)}, true
		case "turn.failed":
			if hit := limitInText("codex", e.Error.Message, now(), time.Local); hit != nil {
				limit = hit
			}
			return []string{"Stopped: " + firstLine(e.Error.Message, 200)}, true
		case "error":
			if hit := limitInText("codex", e.Message, now(), time.Local); hit != nil {
				limit = hit
			}
			return []string{"Error: " + firstLine(e.Message, 200)}, true
		case "item.started":
			if e.Item.Type == "command_execution" {
				return []string{ActionPrefix + "Run " + firstLine(e.Item.Command, 160)}, true
			}
		case "item.completed":
			switch e.Item.Type {
			case "agent_message":
				if text := strings.TrimSpace(e.Item.Text); text != "" {
					return []string{text}, true
				}
			case "command_execution":
				if e.Item.ExitCode != nil && *e.Item.ExitCode != 0 {
					return []string{fmt.Sprintf("  failed with status %d", *e.Item.ExitCode)}, true
				}
			case "file_change":
				lines := make([]string, 0, len(e.Item.Changes))
				for _, change := range e.Item.Changes {
					lines = append(lines, ActionPrefix+"Edit "+relative(cwd, change.Path))
				}
				return lines, true
			case "web_search":
				return []string{ActionPrefix + "Search the web for " + firstLine(e.Item.Query, 120)}, true
			case "mcp_tool_call":
				return []string{ActionPrefix + "Use " + e.Item.Server + " " + e.Item.Tool}, true
			case "error":
				return []string{"Error: " + firstLine(e.Item.Text, 200)}, true
			}
		}
		return nil, true
	}))
	if limit != nil {
		if usage == nil {
			usage = &Usage{CostUnknown: true}
		}
		usage.UsageLimit = limit
	}
	return calls.into(usage), err
}
