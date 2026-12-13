package harness

import "strconv"

// claudeTasks follows the tasks Claude Code runs beside the agent's turns,
// such as subagents and shell commands, from task_started to the
// task_updated or task_notification that ends them. After the agent's last
// turn, Claude Code waits for the background ones and may stop them, and
// still exits 0. A background task of the main conversation that never ended,
// or that Claude Code stopped with no turn of the agent after it, is work the
// agent started and never saw finish.
type claudeTasks struct {
	byID  map[string]*claudeTask
	order []string
	// main are the ids of the main conversation's tool calls, and background
	// those it asked to run in the background.
	main, background map[string]bool
	// stoppedByAgent are the tasks the agent stopped itself, by task id.
	stoppedByAgent map[string]bool
}

type claudeTask struct {
	description, taskType string
	// main says the main conversation started it, not a subagent.
	main bool
	// background says it ran beside the turn rather than blocking a call.
	background bool
	// status is empty while it runs, then completed, failed or stopped.
	status string
	// unseen says Claude Code stopped it and the agent has taken no turn
	// since.
	unseen bool
}

func newClaudeTasks() *claudeTasks {
	return &claudeTasks{byID: map[string]*claudeTask{}, main: map[string]bool{}, background: map[string]bool{}, stoppedByAgent: map[string]bool{}}
}

// agentStops are the tools with which an agent stops a background task, and
// the input that names the task.
var agentStops = map[string][]string{"TaskStop": {"task_id", "shell_id"}, "KillShell": {"shell_id"}, "KillBash": {"shell_id"}}

// follow takes one event and returns the lines it adds to the log.
func (t *claudeTasks) follow(e event) []string {
	switch {
	case e.Type == "assistant" && e.ParentToolUseID == "":
		t.agentTurn(e)
	case e.Type != "system":
	case e.Subtype == "task_started":
		return t.started(e)
	case e.Subtype == "task_updated":
		var lines []string
		if task := t.byID[e.TaskID]; task != nil && e.Patch.IsBackgrounded != nil && *e.Patch.IsBackgrounded && !task.background {
			task.background = true
			if task.main {
				lines = append(lines, "  moved to the background: "+task.label(false))
			}
		}
		switch e.Patch.Status {
		case "completed", "failed":
			lines = append(lines, t.end(e.TaskID, e.Patch.Status)...)
		case "killed":
			lines = append(lines, t.end(e.TaskID, "stopped")...)
		}
		return lines
	case e.Subtype == "task_notification":
		return t.end(e.TaskID, e.Status)
	}
	return nil
}

// agentTurn notes the main conversation's calls. The agent saw every task
// that had ended before it, so none of them is unseen any more.
func (t *claudeTasks) agentTurn(e event) {
	for _, task := range t.byID {
		task.unseen = false
	}
	for _, b := range e.Message.Content {
		if b.Type != "tool_use" {
			continue
		}
		t.main[b.ID] = true
		if inBackground(b) {
			t.background[b.ID] = true
		}
		for _, key := range agentStops[b.Name] {
			if id, _ := b.Input[key].(string); id != "" {
				t.stoppedByAgent[id] = true
			}
		}
	}
}

func (t *claudeTasks) started(e event) []string {
	if e.TaskID == "" || t.byID[e.TaskID] != nil {
		return nil
	}
	task := &claudeTask{
		description: e.Description,
		taskType:    e.TaskType,
		main:        t.main[e.ToolUseID] || e.ToolUseID == "" && e.ParentTaskID == "",
	}
	switch {
	case e.IsBackgrounded != nil:
		task.background = *e.IsBackgrounded
	case t.background[e.ToolUseID]:
		task.background = true
	default:
		// A workflow, a Monitor watch or an MCP task always runs beside the
		// turn. Only subagents and shell commands say which.
		task.background = e.TaskType != "local_agent" && e.TaskType != "local_bash"
	}
	t.byID[e.TaskID] = task
	t.order = append(t.order, e.TaskID)
	// The call's action line said nothing of the background when the agent
	// did not ask for it.
	if task.main && task.background && e.IsBackgrounded != nil && e.ToolUseID != "" && !t.background[e.ToolUseID] {
		return []string{"  moved to the background: " + task.label(false)}
	}
	return nil
}

// end records how a task ended. Only its first end counts, and a failure the
// agent can still handle shows as a line.
func (t *claudeTasks) end(id, status string) []string {
	task := t.byID[id]
	if task == nil || task.status != "" || status == "" {
		return nil
	}
	task.status = status
	task.unseen = status == "stopped" && !t.stoppedByAgent[id]
	if status == "failed" && task.main && task.background {
		return []string{"  failed: " + task.label(true)}
	}
	return nil
}

// unfinished names the main conversation's background tasks that never
// ended, or that Claude Code stopped after the agent's last turn.
func (t *claudeTasks) unfinished() []string {
	var names []string
	for _, id := range t.order {
		task := t.byID[id]
		if task.main && task.background && (task.status == "" || task.unseen) {
			names = append(names, task.label(true))
		}
	}
	return names
}

// label names a task as the log does: background subagent "Implement it".
func (task *claudeTask) label(background bool) string {
	kind := "task"
	switch task.taskType {
	case "local_agent":
		kind = "subagent"
	case "local_bash":
		kind = "command"
	case "local_workflow":
		kind = "workflow"
	case "local_monitor":
		kind = "monitor"
	}
	if background {
		kind = "background " + kind
	}
	if description := firstLine(task.description, 120); description != "" {
		kind += " " + strconv.Quote(description)
	}
	return kind
}

// inBackground says whether a tool call asked to run in the background.
func inBackground(b block) bool {
	background, _ := b.Input["run_in_background"].(bool)
	return background
}
