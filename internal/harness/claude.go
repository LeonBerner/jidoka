package harness

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// Claude runs Claude Code headless and reads its stream-json output. It loads
// only the runner's own settings, since a workspace's .claude/ and .mcp.json
// can start hooks and MCP servers before the agent's first turn.
type Claude struct{}

// claudeEnv is what Claude Code runs with, on its command line and through
// its adapter. It sets no ceiling on how long Claude Code waits for
// background work after the last turn. So the step's idle_timeout and timeout
// bound that work, and Claude Code does not stop it after 10 minutes and exit
// 0.
var claudeEnv = []string{"CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=0"}

// claudeDisallowed are the tools Claude Code's agent cannot call, on its
// command line and through its adapter. A wake-up it schedules holds the run
// open, printing nothing, until it fires, up to an hour later. So a finished
// agent with one pending hits the step's idle_timeout. Background commands and
// monitors wait for what an agent waits on, and end when it does.
var claudeDisallowed = []string{"ScheduleWakeup", "CronCreate"}

func (Claude) Command(request Request) ([]string, string) {
	args := []string{"claude", "--print", "--verbose", "--output-format", "stream-json", "--dangerously-skip-permissions", "--setting-sources", "user", "--disallowedTools", strings.Join(claudeDisallowed, ","), "--append-system-prompt", request.System}
	if request.Model != "" {
		args = append(args, "--model", request.Model)
	}
	if request.Effort != "" {
		args = append(args, "--effort", request.Effort)
	}
	if request.Advisor != "" {
		args = append(args, "--advisor", request.Advisor)
	}
	return args, request.Prompt
}

func (Claude) Format(r io.Reader, w io.Writer, cwd string, meter Meter) (*Usage, error) {
	return Format(r, w, cwd, meter)
}

// cwd shortens file paths in actions.
func Format(r io.Reader, w io.Writer, cwd string, meter Meter) (*Usage, error) {
	return formatClaude(r, w, cwd, meter, time.Now)
}

// claudeEvents are the event types Claude Code's stream-json writes. A JSON
// line of any other type is not Claude Code's, so it passes through.
var claudeEvents = map[string]bool{"system": true, "assistant": true, "user": true, "result": true, "rate_limit_event": true}

type event struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	Model   string `json:"model"`
	Message struct {
		ID      string       `json:"id"`
		Usage   *claudeUsage `json:"usage"`
		Content []block      `json:"content"`
	} `json:"message"`
	IsError    bool        `json:"is_error"`
	Result     string      `json:"result"`
	NumTurns   int         `json:"num_turns"`
	DurationMS int64       `json:"duration_ms"`
	TotalCost  float64     `json:"total_cost_usd"`
	Usage      claudeUsage `json:"usage"`
	RateLimit  struct {
		Status      string  `json:"status"`
		ResetsAt    int64   `json:"resetsAt"`
		Type        string  `json:"rateLimitType"`
		Utilization float64 `json:"utilization"`
		// ErrorCode credits_required means the included usage is gone
		// until someone buys credits.
		ErrorCode      string `json:"errorCode"`
		IsUsingOverage bool   `json:"isUsingOverage"`
	} `json:"rate_limit_info"`
}

type claudeUsage struct {
	Input         int64 `json:"input_tokens"`
	Output        int64 `json:"output_tokens"`
	CacheCreation int64 `json:"cache_creation_input_tokens"`
	CacheRead     int64 `json:"cache_read_input_tokens"`
}

// usage is what u counts, at no cost the stream says.
func (u claudeUsage) usage() *Usage {
	return &Usage{
		Tokens:      u.Input + u.Output + u.CacheCreation + u.CacheRead,
		Input:       tokens(u.Input + u.CacheCreation + u.CacheRead),
		CachedInput: tokens(u.CacheRead),
		Output:      tokens(u.Output),
	}
}

// claudeMessages adds up the usage of each assistant message as the stream
// goes, before the result says the turn's total. One message can come in
// several events with the same ID, so each ID counts once, at its latest
// usage.
type claudeMessages struct {
	order []string
	byID  map[string]claudeUsage
}

func (m *claudeMessages) add(id string, u claudeUsage) *Usage {
	if m.byID == nil {
		m.byID = map[string]claudeUsage{}
	}
	if _, seen := m.byID[id]; !seen {
		m.order = append(m.order, id)
	}
	m.byID[id] = u
	var total claudeUsage
	for _, each := range m.byID {
		total.Input += each.Input
		total.Output += each.Output
		total.CacheCreation += each.CacheCreation
		total.CacheRead += each.CacheRead
	}
	running := total.usage()
	// The messages carry no cost: only the result does.
	running.CostUnknown = true
	return running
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

// formatClaude reports the usage of the last result, as Claude Code can take
// another turn after one when background work ends. Once the stream ends it
// says how background work ended, and lists what did not finish in the
// usage's Unfinished. It reports a usage limit that stopped the agent, unless
// the agent called a tool or finished its turn after it. Such a limit is one
// a rate_limit_event rejected, or one a failed result's text names.
func formatClaude(r io.Reader, w io.Writer, cwd string, meter Meter, now func() time.Time) (*Usage, error) {
	var usage *Usage
	var model string
	var limit *runnerv1.UsageLimit
	// running is what the messages of a turn with no result yet have spent.
	var running *Usage
	var messages claudeMessages
	calls := newToolLog(now)
	ended := func() *Usage {
		if limit != nil {
			if usage == nil {
				usage = &Usage{}
			}
			usage.UsageLimit = limit
		}
		return calls.into(withModel(usage, model))
	}
	tasks := newClaudeTasks()
	// A turn cut off before its result still reports what its messages spent.
	settle := func() {
		switch {
		case running == nil:
		case usage == nil:
			usage = running
		default:
			usage = usage.plus(*running)
		}
		running = nil
	}
	err := eachLine(r, w, cwd, calls.noting(func(line string) ([]string, bool) {
		var parsed event
		if json.Unmarshal([]byte(line), &parsed) != nil || !claudeEvents[parsed.Type] {
			return nil, false
		}
		if parsed.Type == "system" && parsed.Subtype == "init" && parsed.Model != "" {
			model = parsed.Model
		}
		if parsed.Type == "system" && strings.HasPrefix(parsed.Subtype, "task_") {
			var task taskEvent
			if json.Unmarshal([]byte(line), &task) == nil {
				tasks.event(parsed.Subtype, task)
			}
		}
		switch {
		case parsed.Type == "rate_limit_event":
			if hit := claudeLimit(parsed, now()); hit != nil {
				limit = hit
			}
		case parsed.Type == "result" && !parsed.IsError && parsed.Result != "":
			limit = nil
		case parsed.Type == "result" && parsed.IsError && limit == nil:
			limit = limitInText("claude", parsed.Result, now(), time.Local)
		}
		if parsed.Type == "assistant" && parsed.Message.ID != "" && parsed.Message.Usage != nil {
			running = messages.add(parsed.Message.ID, *parsed.Message.Usage)
			metered(meter, running)
		}
		if parsed.Type == "result" {
			usage = parsed.Usage.usage()
			usage.Cost = parsed.TotalCost
			metered(meter, usage)
			// A turn after this one counts its messages afresh.
			messages, running = claudeMessages{}, nil
		}
		for _, b := range parsed.Message.Content {
			switch b.Type {
			case "tool_use":
				calls.begin(b.ID, b.Name, b.Input)
				tasks.call(b)
				limit = nil
			case "tool_result":
				calls.end(b.ToolUseID, b.IsError, b.Content)
			}
		}
		return describe(parsed, cwd), true
	}))
	settle()
	if err != nil {
		return ended(), err
	}
	lines, unfinished := tasks.outcome()
	for _, line := range lines {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return ended(), err
		}
	}
	if len(unfinished) > 0 && usage == nil {
		usage = &Usage{}
	}
	if usage != nil {
		usage.Unfinished = unfinished
	}
	return ended(), nil
}

func describe(e event, cwd string) []string {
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
				lines = append(lines, ActionPrefix+action(b, cwd))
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

func action(b block, cwd string) string {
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
		if background, _ := b.Input["run_in_background"].(bool); background {
			return "Start a background subagent: " + firstLine(text("description"), 120)
		}
		return "Start a subagent: " + firstLine(text("description"), 120)
	case "TodoWrite":
		return "Update the plan"
	}
	return "Use " + b.Name
}

// A tool result is a string or a list of text blocks.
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
