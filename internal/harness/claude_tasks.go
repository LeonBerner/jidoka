package harness

import (
	"fmt"
	"slices"
)

// taskEnd is where one of Claude Code's tasks (a subagent, a shell command, a
// workflow or a monitor) stands. A task that is running can end, and an ended
// one can run again, as Claude Code can resume a subagent under its id.
type taskEnd int

const (
	taskRunning taskEnd = iota
	taskCompleted
	taskFailed
	taskStopped
)

// taskEnds reads the status of a task_notification or a task_updated patch.
// A patch says killed where the notification says stopped. Any other status
// leaves the task as it was.
var taskEnds = map[string]taskEnd{
	"pending": taskRunning, "running": taskRunning,
	"completed": taskCompleted,
	"failed":    taskFailed,
	"stopped":   taskStopped, "killed": taskStopped, "cancelled": taskStopped,
}

// taskKinds names a task by its task_type in the lines Jidoka writes.
var taskKinds = map[string]string{
	"local_agent": "subagent", "local_bash": "command", "local_workflow": "workflow", "local_monitor": "monitor",
}

// claudeTask is one task Claude Code started.
type claudeTask struct {
	kind, description string
	// background is whether the task ran on after the call that started it,
	// so the agent's turn could end before it did.
	background bool
	end        taskEnd
	// stoppedByAgent is whether the agent stopped it itself, with TaskStop.
	stoppedByAgent bool
}

// claudeTasks follows Claude Code's tasks through its stream, so a turn that
// ended while its background work ran on, and was stopped, does not pass for
// done. A task starts with task_started and ends with a task_notification or
// a task_updated patch with an end status: claude-agent-acp notes that only
// the patch comes with every end.
type claudeTasks struct {
	byID  map[string]*claudeTask
	order []string
	// backgroundCalls are the tool calls that asked for the background, by
	// id: a task they start runs there.
	backgroundCalls map[string]bool
	// agentStops are the ids of the tasks the agent stopped.
	agentStops map[string]bool
}

func newClaudeTasks() *claudeTasks {
	return &claudeTasks{byID: map[string]*claudeTask{}, backgroundCalls: map[string]bool{}, agentStops: map[string]bool{}}
}

// taskEvent is what a task's events say about it.
type taskEvent struct {
	TaskID         string `json:"task_id"`
	ToolUseID      string `json:"tool_use_id"`
	Description    string `json:"description"`
	TaskType       string `json:"task_type"`
	IsBackgrounded *bool  `json:"is_backgrounded"`
	Status         string `json:"status"`
	Patch          struct {
		Status         string `json:"status"`
		IsBackgrounded *bool  `json:"is_backgrounded"`
		Description    string `json:"description"`
	} `json:"patch"`
}

// call notes a tool call that asks for the background, and a TaskStop.
func (t *claudeTasks) call(b block) {
	if background, _ := b.Input["run_in_background"].(bool); background {
		t.backgroundCalls[b.ID] = true
	}
	if b.Name == "TaskStop" || b.Name == "KillShell" {
		for _, key := range []string{"task_id", "shell_id"} {
			if id, _ := b.Input[key].(string); id != "" {
				t.agentStops[id] = true
			}
		}
	}
}

// event follows a system event of the stream, when it is about a task.
func (t *claudeTasks) event(subtype string, e taskEvent) {
	if e.TaskID == "" {
		return
	}
	task := t.byID[e.TaskID]
	if task == nil {
		if subtype != "task_started" {
			return
		}
		task = &claudeTask{kind: "task"}
		t.byID[e.TaskID] = task
		t.order = append(t.order, e.TaskID)
	}
	switch subtype {
	case "task_started":
		task.end, task.stoppedByAgent = taskRunning, false
		if kind, ok := taskKinds[e.TaskType]; ok {
			task.kind = kind
		}
		if e.Description != "" {
			task.description = e.Description
		}
		task.background = task.background || t.backgroundCalls[e.ToolUseID] || isBackground(e.IsBackgrounded, e.TaskType)
	case "task_updated":
		if e.Patch.IsBackgrounded != nil && *e.Patch.IsBackgrounded {
			task.background = true
		}
		if e.Patch.Description != "" {
			task.description = e.Patch.Description
		}
		t.settle(e.TaskID, task, e.Patch.Status)
	case "task_notification":
		t.settle(e.TaskID, task, e.Status)
	}
}

// isBackground reads task_started's is_backgrounded, which Claude Code sets
// for subagents and shell commands. Its other tasks always run in the
// background.
func isBackground(backgrounded *bool, taskType string) bool {
	if backgrounded != nil {
		return *backgrounded
	}
	return taskType != "local_agent" && taskType != "local_bash"
}

// settle notes a task's new status. The first end of a run stands: the
// notification that follows a patch says the same.
func (t *claudeTasks) settle(id string, task *claudeTask, status string) {
	end, known := taskEnds[status]
	switch {
	case !known:
	case end == taskRunning:
		task.end, task.stoppedByAgent = taskRunning, false
	case task.end == taskRunning:
		task.end = end
		task.stoppedByAgent = end == taskStopped && t.agentStops[id]
	}
}

// handedBack are the kinds of task that hold Claude Code's run open until
// they end, after which it hands their end to the agent in another turn:
// shell commands and monitors. They run checks and watch for things, so one
// left over, such as a monitor that never fired, is noted and fails nothing,
// as through ACP.
var handedBack = map[string]bool{"command": true, "monitor": true}

// outcome says how the background work ended once the stream has, and which
// of it did not finish: a subagent or workflow stopped by anyone but the
// agent, or still running, since its work is the step's. Work that failed is
// the agent's to handle, so it is only noted.
func (t *claudeTasks) outcome() (lines, unfinished []string) {
	for _, id := range t.order {
		task := t.byID[id]
		if !task.background {
			continue
		}
		description := task.description
		if description == "" {
			description = id
		}
		name := fmt.Sprintf("background %s %q", task.kind, firstLine(description, 120))
		switch {
		case task.end == taskFailed:
			lines = append(lines, "  failed: "+name)
		case task.end == taskCompleted, task.stoppedByAgent:
		case handedBack[task.kind]:
			lines = append(lines, "  cut off: "+name)
		default:
			lines = append(lines, "Stopped: "+name+" did not finish")
			unfinished = append(unfinished, name)
		}
	}
	return lines, slices.Clip(unfinished)
}
