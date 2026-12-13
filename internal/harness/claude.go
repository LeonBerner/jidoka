package harness

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// Claude runs Claude Code headless and reads its stream-json output. It loads
// only the runner's own settings, since a workspace's .claude/ and .mcp.json
// can start hooks and MCP servers before the agent's first turn.
type Claude struct{}

func (Claude) Command(request Request) ([]string, string) {
	args := []string{"claude", "--print", "--verbose", "--output-format", "stream-json", "--dangerously-skip-permissions", "--setting-sources", "user", "--append-system-prompt", request.System}
	if request.Model != "" {
		args = append(args, "--model", request.Model)
	}
	return args, request.Prompt
}

// claudeEnv is what Claude Code runs with, on its command line and through
// its adapter. It waits for background work after the agent's last turn with
// no ceiling of its own, so the step's idle_timeout and timeout bound that
// work, and say why when they stop it.
var claudeEnv = []string{"CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=0"}

func (Claude) Format(r io.Reader, w io.Writer, cwd string) (*Usage, error) { return Format(r, w, cwd) }

// Format copies Claude Code's stream-json output from r to w as readable
// lines. cwd shortens file paths in actions.
func Format(r io.Reader, w io.Writer, cwd string) (*Usage, error) {
	return formatClaude(r, w, cwd, time.Now)
}

// claudeEvents are the event types Claude Code's stream-json writes. A JSON
// line of any other type is not Claude Code's, so it passes through.
var claudeEvents = map[string]bool{"system": true, "assistant": true, "user": true, "result": true, "rate_limit_event": true}

type event struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	Model   string `json:"model"`
	Message struct {
		Content []block `json:"content"`
	} `json:"message"`
	IsError    bool    `json:"is_error"`
	NumTurns   int     `json:"num_turns"`
	DurationMS int64   `json:"duration_ms"`
	TotalCost  float64 `json:"total_cost_usd"`
	Usage      struct {
		Input         int64 `json:"input_tokens"`
		Output        int64 `json:"output_tokens"`
		CacheCreation int64 `json:"cache_creation_input_tokens"`
		CacheRead     int64 `json:"cache_read_input_tokens"`
	} `json:"usage"`
	// task_started, task_updated, task_notification and
	// background_tasks_changed: the tasks Claude Code runs beside a turn.
	TaskID         string `json:"task_id"`
	ToolUseID      string `json:"tool_use_id"`
	Description    string `json:"description"`
	TaskType       string `json:"task_type"`
	IsBackgrounded bool   `json:"is_backgrounded"`
	Ambient        bool   `json:"ambient"`
	SkipTranscript bool   `json:"skip_transcript"`
	Status         string `json:"status"`
	Patch          struct {
		IsBackgrounded *bool `json:"is_backgrounded"`
	} `json:"patch"`
	Tasks []struct {
		TaskID string `json:"task_id"`
	} `json:"tasks"`
	RateLimit struct {
		Status      string  `json:"status"`
		ResetsAt    int64   `json:"resetsAt"`
		Type        string  `json:"rateLimitType"`
		Utilization float64 `json:"utilization"`
	} `json:"rate_limit_info"`
}

type block struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	ToolUseID string          `json:"tool_use_id"`
	Text      string          `json:"text"`
	Name      string          `json:"name"`
	Input     map[string]any  `json:"input"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

func formatClaude(r io.Reader, w io.Writer, cwd string, now func() time.Time) (*Usage, error) {
	var usage *Usage
	var model string
	calls := newToolLog(now)
	tasks := newClaudeTasks()
	// held are assistant events that wait to show until Claude Code says
	// whether the subagent they start runs in the background, and the
	// events after them, so lines keep their order.
	var held []event
	release := func() []string {
		var lines []string
		for _, e := range held {
			lines = append(lines, describe(e, cwd, tasks)...)
		}
		held = nil
		return lines
	}
	err := eachLine(r, w, cwd, func(line string) ([]string, bool) {
		var parsed event
		if json.Unmarshal([]byte(line), &parsed) != nil || !claudeEvents[parsed.Type] {
			return nil, false
		}
		if parsed.Type == "system" && parsed.Subtype == "init" && parsed.Model != "" {
			model = parsed.Model
		}
		if parsed.Type == "result" {
			u := parsed.Usage
			usage = &Usage{
				Tokens: u.Input + u.Output + u.CacheCreation + u.CacheRead,
				Cost:   parsed.TotalCost,
				Input:  tokens(u.Input + u.CacheCreation + u.CacheRead),
				Output: tokens(u.Output),
			}
		}
		for _, b := range parsed.Message.Content {
			switch b.Type {
			case "tool_use":
				calls.begin(b.ID, b.Name)
			case "tool_result":
				calls.end(b.ToolUseID, b.IsError)
			}
		}
		lines := tasks.read(parsed)
		if parsed.Type == "assistant" && (len(held) > 0 || tasks.waitsFor(parsed)) {
			held = append(held, parsed)
		} else {
			lines = append(lines, describe(parsed, cwd, tasks)...)
			if parsed.Type != "system" || len(lines) > 0 {
				lines = append(release(), lines...)
			}
		}
		if len(held) > 0 && !slices.ContainsFunc(held, tasks.waitsFor) {
			lines = append(lines, release()...)
		}
		return lines, true
	})
	unfinished := tasks.unfinished()
	for _, line := range append(release(), unfinished...) {
		if _, writeErr := fmt.Fprintln(w, unlinkFiles(cwd, line)); writeErr != nil && err == nil {
			err = writeErr
		}
	}
	usage = withModel(usage, model)
	if len(unfinished) > 0 {
		if usage == nil {
			usage = &Usage{}
		}
		usage.Unfinished = unfinished
	}
	return calls.into(usage), err
}

func describe(e event, cwd string, tasks *claudeTasks) []string {
	switch e.Type {
	case "system":
		if e.Subtype == "init" && e.Model != "" {
			return []string{startLine(title("claude"), e.Model)}
		}
	case "assistant":
		var lines []string
		for _, b := range e.Message.Content {
			switch b.Type {
			case "text":
				if text := strings.TrimSpace(b.Text); text != "" {
					lines = append(lines, text)
				}
			case "tool_use":
				lines = append(lines, ActionPrefix+action(b, cwd, tasks.inBackground(b)))
			}
		}
		return lines
	case "user":
		var lines []string
		for _, b := range e.Message.Content {
			if b.Type == "tool_result" && b.IsError {
				lines = append(lines, "  failed: "+firstLine(resultText(b.Content), 200))
			}
		}
		return lines
	case "rate_limit_event":
		return rateLimit(e)
	case "result":
		summary := fmt.Sprintf("Finished after %d turns in %s", e.NumTurns, (time.Duration(e.DurationMS) * time.Millisecond).Round(time.Second))
		if e.TotalCost > 0 {
			summary += fmt.Sprintf(", $%.2f", e.TotalCost)
		}
		if e.IsError {
			summary = "Stopped (" + e.Subtype + ") after " + strings.TrimPrefix(summary, "Finished after ")
		}
		return []string{summary}
	}
	return nil
}

// rateLimit says when Claude Code is near or over its rate limit. Within the
// limit, which it reports often, it says nothing.
func rateLimit(e event) []string {
	limit := "the rate limit"
	if e.RateLimit.Type != "" {
		limit = "the " + strings.ReplaceAll(e.RateLimit.Type, "_", "-") + " rate limit"
	}
	switch e.RateLimit.Status {
	case "allowed_warning":
		notice := "Near " + limit
		if e.RateLimit.Utilization > 0 {
			notice += fmt.Sprintf(" (%.0f%% used)", e.RateLimit.Utilization*100)
		}
		return []string{notice}
	case "rejected":
		notice := "Hit " + limit
		if e.RateLimit.ResetsAt > 0 {
			notice += ", resets at " + time.Unix(e.RateLimit.ResetsAt, 0).UTC().Format("2006-01-02 15:04 UTC")
		}
		return []string{notice}
	}
	return nil
}

// action names one tool call in a few words: the command it ran, the file it
// touched or what it searched for. background says the call started a
// subagent in the background.
func action(b block, cwd string, background bool) string {
	text := func(key string) string {
		value, _ := b.Input[key].(string)
		return value
	}
	path := func() string {
		file := text("file_path")
		if file == "" {
			file = text("notebook_path")
		}
		return relative(cwd, file)
	}
	switch b.Name {
	case "Bash":
		return "Run " + firstLine(text("command"), 160)
	case "Read":
		return "Read " + path()
	case "Edit", "MultiEdit":
		return "Edit " + path()
	case "Write":
		return "Write " + path()
	case "NotebookEdit":
		return "Edit " + path()
	case "Grep":
		return "Search for " + firstLine(text("pattern"), 120)
	case "Glob":
		return "Find " + firstLine(text("pattern"), 120)
	case "WebFetch":
		return "Fetch " + text("url")
	case "WebSearch":
		return "Search the web for " + firstLine(text("query"), 120)
	case "Task", "Agent":
		if background {
			return "Start a background subagent: " + firstLine(text("description"), 120)
		}
		return "Start a subagent: " + firstLine(text("description"), 120)
	case "TodoWrite":
		return "Update the plan"
	}
	return "Use " + b.Name
}

// resultText reads a tool result, which is a string or a list of text blocks.
func resultText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []block
	if json.Unmarshal(raw, &blocks) == nil {
		parts := make([]string, 0, len(blocks))
		for _, b := range blocks {
			parts = append(parts, b.Text)
		}
		return strings.Join(parts, "\n")
	}
	return ""
}
