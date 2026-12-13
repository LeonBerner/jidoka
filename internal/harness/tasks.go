package harness

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Claude Code runs some work as tasks: subagents, shell commands, workflows
// and watches. A task runs in the background when the agent asked for that,
// or when Claude Code moved a long subagent or command there itself, and then
// it can outlast the agent's turn. Claude Code's stream-json, and the raw SDK
// messages claude-agent-acp forwards, report each task's start
// (system/task_started), changes such as a move to the background or an end
// (system/task_updated), and its end (system/task_notification), all keyed by
// task_id.

// taskMessage is what the log reads of a system/task_* message.
type taskMessage struct {
	Subtype        string `json:"subtype"`
	TaskID         string `json:"task_id"`
	ToolUseID      string `json:"tool_use_id"`
	Description    string `json:"description"`
	TaskType       string `json:"task_type"`
	IsBackgrounded *bool  `json:"is_backgrounded"`
	Status         string `json:"status"`
	Patch          struct {
		IsBackgrounded *bool  `json:"is_backgrounded"`
		Status         string `json:"status"`
	} `json:"patch"`
}

// isTaskMessage says whether a system message's subtype is one taskLog reads.
func isTaskMessage(subtype string) bool {
	return subtype == "task_started" || subtype == "task_updated" || subtype == "task_notification"
}

// claudeTask is one task and how it ended.
type claudeTask struct {
	toolUseID, description, taskType string
	// backgrounded is whether the task runs, or ran, in the background.
	backgrounded bool
	// status is "" while the task runs, then completed, failed or stopped.
	status string
	// endedAfter is how many results came before the task ended. A task that
	// was stopped after the last result was stopped once the agent's turns
	// were over, so the agent never saw it.
	endedAfter int
}

// kind says what the task is: subagent, command, workflow or task.
func (t *claudeTask) kind() string {
	switch t.taskType {
	case "local_agent":
		return "subagent"
	case "local_bash":
		return "command"
	case "local_workflow":
		return "workflow"
	}
	return "task"
}

// name names the task for the log: subagent "Fix it", or background
// subagent "Fix it" once it runs in the background.
func (t *claudeTask) name() string {
	kind := t.kind()
	if t.backgrounded {
		kind = "background " + kind
	}
	return fmt.Sprintf("%s %q", kind, firstLine(t.description, 120))
}

// canRunInForeground says whether the task's type runs in the foreground
// until it is moved: only subagents and commands do.
func (t *claudeTask) canRunInForeground() bool {
	return t.taskType == "local_agent" || t.taskType == "local_bash"
}

// taskLog follows Claude Code's tasks through one agent's run.
type taskLog struct {
	tasks map[string]*claudeTask
	order []string
	// backgroundCalls are the tool calls that asked to run in the background,
	// by id. A task's tool_use_id names the call that started it.
	backgroundCalls map[string]bool
	// results is how many result messages came: one each time the agent
	// ended a turn.
	results int
}

func newTaskLog() *taskLog {
	return &taskLog{tasks: map[string]*claudeTask{}, backgroundCalls: map[string]bool{}}
}

// call notes a tool call that asks to run in the background.
func (l *taskLog) call(id string, input map[string]any) {
	if background, _ := input["run_in_background"].(bool); !background {
		return
	}
	l.backgroundCalls[id] = true
	// The task may have started before its call came through.
	for _, task := range l.tasks {
		if task.toolUseID == id {
			task.backgrounded = true
		}
	}
}

// result notes that the agent ended a turn.
func (l *taskLog) result() { l.results++ }

// message follows one system/task_* message, and returns the lines it shows:
// a task moved to the background, and a background task that failed.
func (l *taskLog) message(m taskMessage) []string {
	if m.TaskID == "" {
		return nil
	}
	task, known := l.tasks[m.TaskID]
	if !known {
		task = &claudeTask{}
		l.tasks[m.TaskID] = task
		l.order = append(l.order, m.TaskID)
	}
	if m.ToolUseID != "" {
		task.toolUseID = m.ToolUseID
	}
	if m.Description != "" {
		task.description = m.Description
	}
	if m.TaskType != "" {
		task.taskType = m.TaskType
	}
	var lines []string
	switch m.Subtype {
	case "task_started":
		// A task that starts again, such as a subagent Claude Code resumed,
		// runs again.
		task.status = ""
		asked := l.backgroundCalls[task.toolUseID]
		background := asked || !task.canRunInForeground()
		if m.IsBackgrounded != nil {
			background = *m.IsBackgrounded || asked
		}
		if background && !task.backgrounded && !asked && task.canRunInForeground() {
			lines = append(lines, l.moved(task))
		}
		task.backgrounded = background
	case "task_updated":
		if moved := m.Patch.IsBackgrounded; moved != nil && *moved && !task.backgrounded {
			lines = append(lines, l.moved(task))
			task.backgrounded = true
		}
		lines = append(lines, l.end(task, m.Patch.Status)...)
	case "task_notification":
		lines = append(lines, l.end(task, m.Status)...)
	}
	return lines
}

// moved is the action line of a task Claude Code moved to the background by
// itself, such as a command that reached its timeout. It explains why the
// run stays open after the agent's last line.
func (l *taskLog) moved(task *claudeTask) string {
	return ActionPrefix + "Move to the background: " + fmt.Sprintf("%s %q", task.kind(), firstLine(task.description, 120))
}

// end notes the task's status, when it is an end, or that it runs again. It
// shows a background task that failed: the agent hears of it and handles it.
// Claude Code may send one end both as an update and as a notification.
func (l *taskLog) end(task *claudeTask, status string) []string {
	switch status {
	case "running", "pending":
		task.status = ""
		return nil
	case "completed", "failed":
	case "stopped", "killed", "cancelled":
		status = "stopped"
	default:
		return nil
	}
	if task.status != "" {
		return nil
	}
	task.status, task.endedAfter = status, l.results
	if status == "failed" && task.backgrounded {
		return []string{"  failed: " + task.name()}
	}
	return nil
}

// running lists the background tasks that have not ended.
func (l *taskLog) running() []*claudeTask {
	var running []*claudeTask
	for _, id := range l.order {
		if task := l.tasks[id]; task.backgrounded && task.status == "" {
			running = append(running, task)
		}
	}
	return running
}

// unfinished lists the background tasks the agent's run left undone: ones
// that never ended, and ones stopped after the agent's last turn, as Claude
// Code stops what still runs when it gives up waiting.
func (l *taskLog) unfinished() []*claudeTask {
	var unfinished []*claudeTask
	for _, id := range l.order {
		task := l.tasks[id]
		if task.backgrounded && (task.status == "" || task.status == "stopped" && task.endedAfter == l.results) {
			unfinished = append(unfinished, task)
		}
	}
	return unfinished
}

// errUnfinished is why a run whose agent exited 0 still failed: background
// work it started did not finish.
var errUnfinished = errors.New("background work did not finish")

// unfinishedError names the tasks a run left undone, or is nil.
func unfinishedError(tasks []*claudeTask) error {
	if len(tasks) == 0 {
		return nil
	}
	names := make([]string, 0, len(tasks))
	for _, task := range tasks {
		names = append(names, task.name())
	}
	return fmt.Errorf("%w: %s", errUnfinished, strings.Join(names, ", "))
}

// parseTaskMessage reads a system/task_* message, and says whether it is one.
func parseTaskMessage(raw []byte) (taskMessage, bool) {
	var m taskMessage
	var kind struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &kind) != nil || kind.Type != "system" || json.Unmarshal(raw, &m) != nil || !isTaskMessage(m.Subtype) {
		return taskMessage{}, false
	}
	return m, true
}
