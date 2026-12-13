package harness

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

// Claude runs Claude Code headless and reads its stream-json output. It loads
// only the runner's own settings, since a workspace's .claude/ and .mcp.json
// can start hooks and MCP servers before the agent's first turn.
type Claude struct{}

// claudeEnv lifts the ceiling on how long Claude Code waits for background
// work after its last turn, 10 minutes by default, after which it stops the
// work and exits 0 as if it were done. The step's idle_timeout and timeout
// bound the wait instead, and say why they stopped it.
var claudeEnv = []string{"CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=0"}

func (Claude) Command(request Request) ([]string, string) {
	args := []string{"claude", "--print", "--verbose", "--output-format", "stream-json", "--dangerously-skip-permissions", "--setting-sources", "user", "--append-system-prompt", request.System}
	if request.Model != "" {
		args = append(args, "--model", request.Model)
	}
	return args, request.Prompt
}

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
	RateLimit struct {
		Status      string  `json:"status"`
		ResetsAt    int64   `json:"resetsAt"`
		Type        string  `json:"rateLimitType"`
		Utilization float64 `json:"utilization"`
	} `json:"rate_limit_info"`
	// A task's system events: task_started, task_updated and
	// task_notification.
	TaskID         string `json:"task_id"`
	TaskType       string `json:"task_type"`
	Description    string `json:"description"`
	IsBackgrounded bool   `json:"is_backgrounded"`
	ParentTaskID   string `json:"parent_task_id"`
	Status         string `json:"status"`
	Patch          struct {
		Status         string `json:"status"`
		IsBackgrounded bool   `json:"is_backgrounded"`
	} `json:"patch"`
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

// formatClaude reads the stream to its end, as Claude Code may take another
// turn after a result to handle background work that ended, and writes
// another result. Each result counts the tokens of its own turns, and its
// cost is the run's so far.
func formatClaude(r io.Reader, w io.Writer, cwd string, now func() time.Time) (*Usage, error) {
	var usage *Usage
	var model string
	calls := newToolLog(now)
	tasks := newClaudeTasks()
	err := eachLine(r, w, cwd, func(line string) ([]string, bool) {
		var parsed event
		if json.Unmarshal([]byte(line), &parsed) != nil || !claudeEvents[parsed.Type] {
			return nil, false
		}
		if parsed.Type == "system" && parsed.Subtype == "init" && parsed.Model != "" {
			model = parsed.Model
		}
		if parsed.Type == "result" {
			if usage == nil {
				usage = &Usage{Input: tokens(0), Output: tokens(0)}
			}
			u := parsed.Usage
			usage.Tokens += u.Input + u.Output + u.CacheCreation + u.CacheRead
			usage.Cost = parsed.TotalCost
			*usage.Input += u.Input + u.CacheCreation + u.CacheRead
			*usage.Output += u.Output
		}
		for _, b := range parsed.Message.Content {
			switch b.Type {
			case "tool_use":
				calls.begin(b.ID, b.Name)
				tasks.stopping(b)
			case "tool_result":
				calls.end(b.ToolUseID, b.IsError)
			}
		}
		if parsed.Type == "system" {
			return append(describe(parsed, cwd), tasks.read(parsed)...), true
		}
		return describe(parsed, cwd), true
	})
	if unfinished := tasks.unfinished(); len(unfinished) > 0 && err == nil {
		if usage == nil {
			usage = &Usage{}
		}
		usage.Unfinished = unfinished
		for _, work := range unfinished {
			if _, err = fmt.Fprintf(w, "Stopped: %s did not finish\n", work); err != nil {
				break
			}
		}
	}
	return calls.into(withModel(usage, model)), err
}

// claudeTasks follows the tasks Claude Code runs, by task id: subagents,
// shell commands and other work that can go on in the background after a
// turn. task_started opens one, and task_notification, or a task_updated
// that ends it, closes it. Claude Code may leave out the notification, but
// not the update.
type claudeTasks struct {
	byID  map[string]*claudeTask
	order []string
	// stoppedByAgent are the tasks the agent stopped itself, with TaskStop.
	stoppedByAgent map[string]bool
}

type claudeTask struct {
	kind, description string
	background        bool
	// ofSubagent says a subagent started it, so it is the subagent's to wait
	// for.
	ofSubagent bool
	// status is how it ended: completed, failed or stopped. It is empty while
	// the task runs.
	status string
}

func newClaudeTasks() *claudeTasks {
	return &claudeTasks{byID: map[string]*claudeTask{}, stoppedByAgent: map[string]bool{}}
}

// stopping notes a TaskStop call: the agent stopping its own task.
func (t *claudeTasks) stopping(b block) {
	if b.Name != "TaskStop" {
		return
	}
	for _, key := range []string{"task_id", "shell_id"} {
		if id, _ := b.Input[key].(string); id != "" {
			t.stoppedByAgent[id] = true
		}
	}
}

// read follows a system event, and returns the line that says a background
// task failed.
func (t *claudeTasks) read(e event) []string {
	task := t.byID[e.TaskID]
	switch e.Subtype {
	case "task_started":
		if e.TaskID == "" || task != nil {
			return nil
		}
		kind := "task"
		switch e.TaskType {
		case "local_agent":
			kind = "subagent"
		case "local_bash":
			kind = "command"
		}
		t.byID[e.TaskID] = &claudeTask{kind: kind, description: firstLine(e.Description, 120), background: e.IsBackgrounded, ofSubagent: e.ParentTaskID != ""}
		t.order = append(t.order, e.TaskID)
	case "task_updated":
		if task == nil {
			return nil
		}
		task.background = task.background || e.Patch.IsBackgrounded
		switch e.Patch.Status {
		case "running", "pending":
			// Claude Code can resume a subagent that ended.
			task.status = ""
		case "killed":
			return task.end("stopped")
		case "completed", "failed":
			return task.end(e.Patch.Status)
		}
	case "task_notification":
		if task != nil {
			return task.end(e.Status)
		}
	}
	return nil
}

// end closes the task once with status. A background task that failed is
// the agent's to handle, so it only shows.
func (task *claudeTask) end(status string) []string {
	if task.status != "" || status == "" {
		return nil
	}
	task.status = status
	if status == "failed" && task.background && !task.ofSubagent {
		return []string{"  failed: " + task.name()}
	}
	return nil
}

// name is what the log calls the task: background subagent "Fix the test".
func (task *claudeTask) name() string {
	name := task.kind
	if task.background {
		name = "background " + name
	}
	return name + ` "` + task.description + `"`
}

// unfinished names the tasks of the agent's own that never ended, or that
// Claude Code stopped when the agent had not.
func (t *claudeTasks) unfinished() []string {
	var names []string
	for _, id := range t.order {
		task := t.byID[id]
		if task.ofSubagent || task.status != "" && (task.status != "stopped" || t.stoppedByAgent[id]) {
			continue
		}
		names = append(names, task.name())
	}
	return names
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

// action names one tool call in a few words: the command it ran, the file it
// touched or what it searched for.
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
