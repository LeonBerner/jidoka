package harness

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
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

// claudeEnv lifts Claude Code's ceiling on how long --print waits for
// background work after the last turn, 10 minutes by default, after which it
// stops the work and still exits 0. The step's idle_timeout and timeout bound
// the wait instead, and say why when they end it.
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
	// task_started, task_updated and task_notification: a subagent, shell or
	// other task Claude Code runs beside the conversation.
	TaskID         string `json:"task_id"`
	ToolUseID      string `json:"tool_use_id"`
	Description    string `json:"description"`
	TaskType       string `json:"task_type"`
	IsBackgrounded bool   `json:"is_backgrounded"`
	Status         string `json:"status"`
	Summary        string `json:"summary"`
	Patch          struct {
		Status         string `json:"status"`
		IsBackgrounded bool   `json:"is_backgrounded"`
	} `json:"patch"`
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
	err := eachLine(r, w, cwd, func(line string) ([]string, bool) {
		var parsed event
		if json.Unmarshal([]byte(line), &parsed) != nil || !claudeEvents[parsed.Type] {
			return nil, false
		}
		if parsed.Type == "system" && parsed.Subtype == "init" && parsed.Model != "" {
			model = parsed.Model
		}
		// Several results can come, as a background task's end starts
		// another turn, and the last one covers the whole run.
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
				if background, _ := b.Input["run_in_background"].(bool); background {
					tasks.calledInBackground[b.ID] = true
				}
			case "tool_result":
				calls.end(b.ToolUseID, b.IsError)
			}
		}
		if parsed.Type == "system" {
			return tasks.update(parsed), true
		}
		return describe(parsed, cwd), true
	})
	if unfinished := tasks.unfinished(); len(unfinished) > 0 {
		lines := make([]string, len(unfinished))
		for i, task := range unfinished {
			lines[i] = "Stopped: " + task + " did not finish"
			if _, writeErr := fmt.Fprintln(w, lines[i]); writeErr != nil && err == nil {
				err = writeErr
			}
		}
		if usage == nil {
			usage = &Usage{}
		}
		usage.Unfinished = unfinished
	}
	return calls.into(withModel(usage, model)), err
}

// claudeTask is a subagent, shell or other task that Claude Code ran beside
// the conversation.
type claudeTask struct {
	// what names the task in the log: its kind and description.
	what string
	// background is whether it ran in the background, where nothing waits
	// for it to end.
	background bool
	// status is how it ended: completed, failed or stopped, or empty while
	// it runs.
	status string
}

// claudeTasks follows Claude Code's tasks by their task_id, from
// task_started to task_notification, to tell when background work did not
// finish.
type claudeTasks struct {
	byID  map[string]*claudeTask
	order []string
	// calledInBackground are the tool calls that asked to run in the
	// background, by id.
	calledInBackground map[string]bool
}

func newClaudeTasks() *claudeTasks {
	return &claudeTasks{byID: map[string]*claudeTask{}, calledInBackground: map[string]bool{}}
}

// task returns the task with id, adding it when it is new.
func (t *claudeTasks) task(id string) *claudeTask {
	task, ok := t.byID[id]
	if !ok {
		task = &claudeTask{what: "task"}
		t.byID[id] = task
		t.order = append(t.order, id)
	}
	return task
}

// update follows a system event and returns the lines it shows: the start
// line, and a background task that failed. A stop of the waiting task can
// come as task_updated alone, so its status counts as an end too.
func (t *claudeTasks) update(e event) []string {
	if e.Subtype == "init" && e.Model != "" {
		return []string{startLine(title("claude"), e.Model)}
	}
	if e.TaskID == "" {
		return nil
	}
	switch e.Subtype {
	case "task_started":
		task := t.task(e.TaskID)
		task.what = taskKind(e.TaskType) + taskDescription(e.Description)
		task.background = task.background || e.IsBackgrounded || t.calledInBackground[e.ToolUseID]
		task.status = ""
	case "task_updated":
		task := t.task(e.TaskID)
		task.background = task.background || e.Patch.IsBackgrounded
		if e.Patch.Status == "killed" {
			return t.end(task, "stopped")
		}
		if e.Patch.Status == "completed" || e.Patch.Status == "failed" {
			return t.end(task, e.Patch.Status)
		}
	case "task_notification":
		task := t.task(e.TaskID)
		task.background = task.background || t.calledInBackground[e.ToolUseID]
		if task.what == "task" {
			task.what += taskDescription(e.Summary)
		}
		return t.end(task, e.Status)
	}
	return nil
}

// end records how a task ended. A background task that failed is the agent's
// to handle, so its failure only shows.
func (t *claudeTasks) end(task *claudeTask, status string) []string {
	if status == "" || task.status == status {
		return nil
	}
	task.status = status
	if status == "failed" && task.background {
		return []string{"  failed: background " + task.what}
	}
	return nil
}

// unfinished names the background tasks that Claude Code stopped or that
// never ended, in the order they started.
func (t *claudeTasks) unfinished() []string {
	var names []string
	for _, id := range t.order {
		if task := t.byID[id]; task.background && (task.status == "" || task.status == "stopped") {
			names = append(names, "background "+task.what)
		}
	}
	return names
}

// taskKind names a kind of task as a person would.
func taskKind(taskType string) string {
	switch taskType {
	case "local_agent":
		return "subagent"
	case "local_bash":
		return "shell"
	case "local_workflow":
		return "workflow"
	}
	return "task"
}

// taskDescription is a task's description, quoted after its kind.
func taskDescription(description string) string {
	if description = firstLine(description, 120); description == "" {
		return ""
	}
	return " " + strconv.Quote(description)
}

func describe(e event, cwd string) []string {
	switch e.Type {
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
