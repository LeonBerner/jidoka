package harness

import (
	"fmt"
	"slices"
)

// An ended task can run again, as Claude Code can resume a subagent under its
// id.
type taskEnd int

const (
	taskRunning taskEnd = iota
	taskCompleted
	taskFailed
	taskStopped
)

// A patch says killed where the notification says stopped.
var taskEnds = map[string]taskEnd{
	"pending": taskRunning, "running": taskRunning,
	"completed": taskCompleted,
	"failed":    taskFailed,
	"stopped":   taskStopped, "killed": taskStopped, "cancelled": taskStopped,
}

var taskKinds = map[string]string{
	"local_agent": "subagent", "local_bash": "command", "local_workflow": "workflow", "local_monitor": "monitor",
}

type claudeTask struct {
	kind, description string
	background        bool
	end               taskEnd
	stoppedByAgent    bool
}

// claude-agent-acp notes that only the task_updated patch comes with every end.
type claudeTasks struct {
	byID            map[string]*claudeTask
	order           []string
	backgroundCalls map[string]bool
	agentStops      map[string]bool
}

func newClaudeTasks() *claudeTasks {
	return &claudeTasks{byID: map[string]*claudeTask{}, backgroundCalls: map[string]bool{}, agentStops: map[string]bool{}}
}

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

// The first end of a run stands: the notification that follows a patch says the
// same.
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

// These tasks run checks and watch for things. So one left over, such as a
// monitor that never fired, is noted and fails nothing, as through ACP.
var handedBack = map[string]bool{"command": true, "monitor": true}

// Work that failed is the agent's to handle, so it is only noted.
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
