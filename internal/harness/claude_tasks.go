package harness

import "fmt"

// claudeTasks follows the tasks in Claude Code's stream: the subagents, shell
// commands and other work it runs beside the conversation. Each starts with
// task_started and ends with task_notification, or with a task_updated whose
// status ends it, which may be all that a stop sends. After the last turn,
// Claude Code waits for the work in the background and stops what is still
// running at its wait ceiling, yet exits 0, so the stream is the only sign
// that the agent's work did not finish.
type claudeTasks struct {
	byID  map[string]*claudeTask
	order []*claudeTask
	// calls are the tool calls of the stream, by id, which name the tool
	// that started a task and whether its input asked for the background.
	calls map[string]claudeCall
}

type claudeCall struct {
	name       string
	background bool
}

// claudeTask is one task Claude Code ran.
type claudeTask struct {
	kind, description string
	// background says it runs beside the conversation, which goes on
	// without waiting for it. Only background work can outlive a turn.
	background bool
	// said says the log has said it runs in the background.
	said bool
	// ignored is housekeeping, which Claude Code says is not the agent's
	// activity.
	ignored bool
	// status is how it ended: completed, failed or stopped, or empty while
	// it runs. seen says the main conversation took a turn after it ended,
	// so the agent heard how it ended.
	status string
	seen   bool
}

func newClaudeTasks() *claudeTasks {
	return &claudeTasks{byID: map[string]*claudeTask{}, calls: map[string]claudeCall{}}
}

// call notes a tool call, which may start a task.
func (t *claudeTasks) call(b block) {
	background, _ := b.Input["run_in_background"].(bool)
	t.calls[b.ID] = claudeCall{name: b.Name, background: background}
}

// turn notes that the main conversation took a turn, in which the agent heard
// of every task that had ended.
func (t *claudeTasks) turn() {
	for _, task := range t.order {
		if task.status != "" {
			task.seen = true
		}
	}
}

// task returns the task with id, adding it when it is new.
func (t *claudeTasks) task(id string) *claudeTask {
	task, ok := t.byID[id]
	if !ok {
		task = &claudeTask{kind: "task"}
		t.byID[id] = task
		t.order = append(t.order, task)
	}
	return task
}

// event follows a system event, and returns the lines it writes and whether
// it was a task's.
func (t *claudeTasks) event(e event) ([]string, bool) {
	if e.TaskID == "" {
		return nil, false
	}
	switch e.Subtype {
	case "task_started":
		task := t.task(e.TaskID)
		call := t.calls[e.ToolUseID]
		*task = claudeTask{kind: taskKind(e.TaskType, e.SubagentType, call.name), description: e.Description, ignored: e.Ambient || e.SkipTranscript}
		task.background = call.background
		if e.IsBackgrounded != nil {
			task.background = *e.IsBackgrounded
		}
		// The call's own line says a subagent it asked for in the
		// background runs there.
		task.said = call.background && task.kind == "subagent"
		return t.backgrounded(task), true
	case "task_updated":
		task := t.task(e.TaskID)
		if e.Patch.Description != "" {
			task.description = e.Patch.Description
		}
		var lines []string
		if e.Patch.IsBackgrounded != nil {
			task.background = *e.Patch.IsBackgrounded
			lines = t.backgrounded(task)
		}
		switch e.Patch.Status {
		case "completed", "failed":
			lines = append(lines, t.end(task, e.Patch.Status)...)
		case "killed":
			lines = append(lines, t.end(task, "stopped")...)
		case "running", "pending":
			// Claude Code can resume a subagent that ended under its id.
			task.status, task.seen = "", false
		}
		return lines, true
	case "task_notification":
		_, started := t.byID[e.TaskID]
		task := t.task(e.TaskID)
		if !started {
			// A notification comes for background work, even of a task
			// whose start the stream did not hold.
			task.kind = taskKind(e.TaskType, e.SubagentType, t.calls[e.ToolUseID].name)
			task.background = true
		}
		return t.end(task, e.Status), true
	case "task_progress":
		return nil, true
	}
	return nil, false
}

// backgrounded says once that a task runs in the background, unless its call
// said so.
func (t *claudeTasks) backgrounded(task *claudeTask) []string {
	if task.ignored || !task.background || task.said {
		return nil
	}
	task.said = true
	return []string{"  in the background: " + task.name()}
}

// end notes how a task ended. A background task that failed is the agent's to
// handle, so it is only logged, once.
func (t *claudeTasks) end(task *claudeTask, status string) []string {
	if task.status != "" || status == "" {
		return nil
	}
	task.status, task.seen = status, false
	if status == "failed" && task.background && !task.ignored {
		return []string{"  failed: background " + task.name()}
	}
	return nil
}

// unfinished names the background work that never ended, or that Claude Code
// stopped after the agent's last turn.
func (t *claudeTasks) unfinished() []string {
	var names []string
	for _, task := range t.order {
		if task.ignored || !task.background {
			continue
		}
		if task.status == "" || task.status == "stopped" && !task.seen {
			names = append(names, "background "+task.name())
		}
	}
	return names
}

// name is what kind of work a task is, and its description.
func (task *claudeTask) name() string {
	if task.description == "" {
		return task.kind
	}
	return fmt.Sprintf("%s %q", task.kind, firstLine(task.description, 120))
}

// taskKind names a task's kind from its type, or else from the tool that
// started it.
func taskKind(taskType, subagentType, tool string) string {
	switch {
	case taskType == "local_agent" || subagentType != "" || taskType == "" && (tool == "Agent" || tool == "Task"):
		return "subagent"
	case taskType == "local_bash" || taskType == "" && tool == "Bash":
		return "command"
	case taskType == "local_workflow":
		return "workflow"
	case taskType == "local_monitor" || taskType == "" && tool == "Monitor":
		return "watch"
	}
	return "task"
}
