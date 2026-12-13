package harness

import "strings"

// taskEvent is what Claude Code's stream-json says about a task: a subagent,
// shell command, workflow or Monitor watch that its registry tracks. It
// writes task_started when one starts, task_updated when it moves to the
// background or changes status, and task_notification when it ends.
type taskEvent struct {
	TaskID      string `json:"task_id"`
	ToolUseID   string `json:"tool_use_id"`
	Description string `json:"description"`
	TaskType    string `json:"task_type"`
	// IsBackgrounded is set for subagents and shell commands: false for one
	// whose call waits on it, which may move to the background later.
	IsBackgrounded *bool `json:"is_backgrounded"`
	// Status is how a task_notification's task ended: completed, failed or
	// stopped.
	Status string `json:"status"`
	Patch  struct {
		IsBackgrounded *bool  `json:"is_backgrounded"`
		Status         string `json:"status"`
	} `json:"patch"`
}

// claudeTask is one task the agent started.
type claudeTask struct {
	description, taskType string
	// background says no call waits on the task, so the agent can end its
	// turn while it runs.
	background bool
	// status is how it ended: completed, failed or stopped, or empty while
	// it runs.
	status string
	// answered says the main conversation took a turn after the task was
	// stopped, so the agent saw the stop.
	answered bool
}

// name says what the task is, as `background subagent "Fix the test"`.
func (t *claudeTask) name() string {
	kind := map[string]string{
		"local_agent": "subagent", "remote_agent": "remote subagent", "local_bash": "shell command",
		"local_workflow": "workflow", "local_monitor": "Monitor watch", "monitor_mcp": "Monitor watch",
	}[t.taskType]
	if kind == "" {
		kind = "task"
	}
	if t.background {
		kind = "background " + kind
	}
	if description := firstLine(t.description, 120); description != "" {
		return kind + ` "` + description + `"`
	}
	return kind
}

// taskLog follows the tasks of one Claude Code run, so a run is not called
// done while background work it started was stopped or still runs. Claude
// Code stops background work it has waited on too long after the last turn,
// and still exits 0.
type taskLog struct {
	tasks map[string]*claudeTask
	order []string
	// backgroundCalls are the calls whose input asked for the background.
	backgroundCalls map[string]bool
	// stoppedByAgent are the tasks the agent stopped itself, by task id.
	stoppedByAgent map[string]bool
}

func newTaskLog() *taskLog {
	return &taskLog{tasks: map[string]*claudeTask{}, backgroundCalls: map[string]bool{}, stoppedByAgent: map[string]bool{}}
}

// read takes one event and returns the lines it adds: a background task that
// failed, or a task that moved to the background.
func (l *taskLog) read(e event) []string {
	switch {
	case e.Type == "assistant":
		l.called(e)
	case e.Type != "system" || e.TaskID == "":
	case e.Subtype == "task_started":
		task := &claudeTask{description: e.Description, taskType: e.TaskType}
		task.background = isBackgrounded(e.IsBackgrounded, e.TaskType) || l.backgroundCalls[e.ToolUseID]
		if _, known := l.tasks[e.TaskID]; !known {
			l.order = append(l.order, e.TaskID)
		}
		l.tasks[e.TaskID] = task
	case e.Subtype == "task_updated":
		task := l.tasks[e.TaskID]
		if task == nil {
			return nil
		}
		var lines []string
		if moved := e.Patch.IsBackgrounded; moved != nil && *moved && !task.background && task.status == "" {
			task.background = true
			lines = append(lines, "  moved to the background: "+strings.TrimPrefix(task.name(), "background "))
		}
		switch e.Patch.Status {
		case "completed", "failed", "killed":
			lines = append(lines, l.end(task, e.Patch.Status)...)
		}
		return lines
	case e.Subtype == "task_notification":
		if task := l.tasks[e.TaskID]; task != nil {
			return l.end(task, e.Status)
		}
	}
	return nil
}

// called notes the main conversation's turn and the calls in it that start
// background work or stop a task.
func (l *taskLog) called(e event) {
	if e.ParentToolUseID == "" {
		for _, task := range l.tasks {
			if task.status == "stopped" {
				task.answered = true
			}
		}
	}
	for _, b := range e.Message.Content {
		if b.Type != "tool_use" {
			continue
		}
		if background, _ := b.Input["run_in_background"].(bool); background {
			l.backgroundCalls[b.ID] = true
		}
		switch b.Name {
		case "TaskStop", "KillShell", "KillBash":
			for _, key := range []string{"task_id", "shell_id"} {
				if id, _ := b.Input[key].(string); id != "" {
					l.stoppedByAgent[id] = true
				}
			}
		}
	}
}

// end records how a task ended, once, and says so when background work
// failed: the agent may have ended its turn with it, which is its to handle.
func (l *taskLog) end(task *claudeTask, status string) []string {
	if task.status != "" {
		return nil
	}
	switch status {
	case "completed", "failed":
		task.status = status
	case "stopped", "killed", "cancelled":
		task.status = "stopped"
	default:
		return nil
	}
	if task.status == "failed" && task.background {
		return []string{"  failed: " + task.name()}
	}
	return nil
}

// unfinished names the background work that Claude Code stopped without the
// agent seeing it, or that never ended. The agent may stop its own work.
func (l *taskLog) unfinished() []string {
	var names []string
	for _, id := range l.order {
		task := l.tasks[id]
		if !task.background || l.stoppedByAgent[id] {
			continue
		}
		if task.status == "" || task.status == "stopped" && !task.answered {
			names = append(names, task.name())
		}
	}
	return names
}

// isBackgrounded says whether a task_started's task runs in the background.
// Claude Code says so for subagents and shell commands; a workflow or a
// Monitor watch always does.
func isBackgrounded(said *bool, taskType string) bool {
	if said != nil {
		return *said
	}
	return taskType != "local_agent" && taskType != "local_bash"
}
