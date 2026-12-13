package harness

import (
	"fmt"
	"strings"
)

// claudeTask is one task Claude Code reports in its stream: a subagent, a
// shell command or other work that can outlive the call that started it.
// task_started opens it, and task_notification, or a task_updated patch with
// an end status, closes it.
type claudeTask struct {
	// kind is what the task is, in words: "subagent", "command" or "task".
	kind        string
	description string
	// background is whether the task ran on after the call that started it
	// returned. Only background tasks can outlive the agent's turn, so only
	// they can leave a step's work unfinished.
	background bool
	// status is how the task ended: "completed", "failed" or "stopped". It is
	// empty while the task runs.
	status string
	// seen is whether a result came after the task ended, so the agent took a
	// turn that knew how it ended.
	seen bool
}

// name is the task as a log line names it: background subagent "Fix the
// retry".
func (t *claudeTask) name() string {
	return fmt.Sprintf("background %s %q", t.kind, t.description)
}

// claudeTasks tracks the tasks of one Claude Code stream by task_id, and the
// calls that asked for the background by tool_use_id.
type claudeTasks struct {
	byID  map[string]*claudeTask
	order []string
	// calls are the Agent, Task and Bash calls by id: whether each asked to run
	// in the background, and what it says it does.
	calls map[string]claudeCall
}

type claudeCall struct {
	background  bool
	description string
}

func newClaudeTasks() *claudeTasks {
	return &claudeTasks{byID: map[string]*claudeTask{}, calls: map[string]claudeCall{}}
}

// call notes a tool call that can start a task.
func (c *claudeTasks) call(b block) {
	switch b.Name {
	case "Agent", "Task", "Bash":
	default:
		return
	}
	background, _ := b.Input["run_in_background"].(bool)
	description, _ := b.Input["description"].(string)
	if description == "" {
		description, _ = b.Input["command"].(string)
	}
	c.calls[b.ID] = claudeCall{background: background, description: firstLine(description, 120)}
}

// event reads a task's system event and returns the lines to log.
func (c *claudeTasks) event(e event) []string {
	switch e.Subtype {
	case "task_started":
		if e.TaskID == "" {
			return nil
		}
		call := c.calls[e.ToolUseID]
		task, known := c.byID[e.TaskID]
		if !known {
			task = &claudeTask{}
			c.byID[e.TaskID] = task
			c.order = append(c.order, e.TaskID)
		}
		task.kind = taskKind(e.TaskType)
		task.description = firstLine(e.Description, 120)
		if task.description == "" {
			task.description = call.description
		}
		task.background = task.background || e.IsBackgrounded || call.background
		// A resumed task starts again.
		task.status, task.seen = "", false
	case "task_updated":
		task := c.byID[e.TaskID]
		if task == nil {
			return nil
		}
		if e.Patch.IsBackgrounded != nil && *e.Patch.IsBackgrounded {
			task.background = true
		}
		return c.end(task, e.Patch.Status)
	case "task_notification":
		if task := c.byID[e.TaskID]; task != nil {
			return c.end(task, e.Status)
		}
	}
	return nil
}

// end closes task with status, when status is an end, and logs a background
// task that failed. A failure the agent's turn goes on from is the agent's to
// handle, so it fails nothing.
func (c *claudeTasks) end(task *claudeTask, status string) []string {
	switch status {
	case "completed", "failed":
	case "stopped", "killed", "cancelled":
		status = "stopped"
	default:
		return nil
	}
	if task.status != "" {
		return nil
	}
	task.status = status
	if status == "failed" && task.background {
		return []string{"  failed: " + task.name()}
	}
	return nil
}

// result notes that the agent took a turn after every task that has ended.
func (c *claudeTasks) result() {
	for _, task := range c.byID {
		if task.status != "" {
			task.seen = true
		}
	}
}

// unfinished names the background tasks whose work was lost: one that never
// ended, and one stopped after the agent's last turn, as Claude Code stops
// background work it has waited on too long. A task stopped while the agent
// still had a turn to come, such as by the agent itself, is not one.
func (c *claudeTasks) unfinished() []string {
	var names []string
	for _, id := range c.order {
		task := c.byID[id]
		if task.background && (task.status == "" || task.status == "stopped" && !task.seen) {
			names = append(names, task.name())
		}
	}
	return names
}

// taskKind names a task_type in words.
func taskKind(taskType string) string {
	switch {
	case taskType == "local_agent" || strings.HasSuffix(taskType, "_agent"):
		return "subagent"
	case taskType == "local_bash":
		return "command"
	}
	return "task"
}

// stoppedLine is the summary of a step whose background task did not finish.
func stoppedLine(name string) string {
	return "Stopped: " + name + " did not finish"
}
