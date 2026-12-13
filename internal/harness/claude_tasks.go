package harness

import "strings"

// claudeTasks follows the tasks Claude Code runs beside a turn: subagents,
// shell commands and workflows, which its stream starts with task_started and
// ends with task_notification or a task_updated whose patch ends it. Claude
// Code waits for its background tasks after the last turn and, at its wait
// ceiling, stops them and still exits 0, so a step that ended with work left
// running did not do it.
type claudeTasks struct {
	byID map[string]*claudeTask
	// order is the ids as the tasks started.
	order []string
	// asked are the ids of the calls that asked to run in the background.
	asked map[string]bool
	// results counts the results so far. Each ends a turn of the agent's.
	results int
}

// claudeTask is one task: a background one may hold the step open after the
// agent's last turn.
type claudeTask struct {
	kind, description string
	background        bool
	// status is "" while the task runs, then completed, failed or stopped.
	status string
	// endedAt is the number of results before the task ended. A task that
	// ended after the last one ended after the agent's last turn.
	endedAt int
}

func newClaudeTasks() *claudeTasks {
	return &claudeTasks{byID: map[string]*claudeTask{}, asked: map[string]bool{}}
}

// call notes a tool call that asked to run in the background.
func (t *claudeTasks) call(b block) {
	if background, _ := b.Input["run_in_background"].(bool); background {
		t.asked[b.ID] = true
	}
}

// system reads a task event and returns the lines it shows.
func (t *claudeTasks) system(e event) []string {
	task := t.byID[e.TaskID]
	switch e.Subtype {
	case "task_started":
		// A Monitor watch only feeds the agent what it watches, and leaves
		// no work undone when it stops.
		if e.TaskType == "local_monitor" || e.TaskID == "" {
			return nil
		}
		if task == nil {
			t.order = append(t.order, e.TaskID)
		}
		t.byID[e.TaskID] = &claudeTask{kind: taskKind(e.TaskType), description: e.Description, background: e.IsBackgrounded || t.asked[e.ToolUseID]}
	case "task_updated":
		if task == nil {
			return nil
		}
		var lines []string
		if moved := e.Patch.IsBackgrounded; moved != nil && *moved && !task.background {
			task.background = true
			lines = append(lines, ActionPrefix+"Move to the background: "+task.kind+` "`+firstLine(task.description, 120)+`"`)
		}
		switch e.Patch.Status {
		case "running", "pending":
			// Claude Code can resume a subagent that ended.
			task.status = ""
		default:
			lines = append(lines, t.end(task, e.Patch.Status)...)
		}
		return lines
	case "task_notification":
		if task != nil {
			return t.end(task, e.Status)
		}
	}
	return nil
}

// result notes the end of one of the agent's turns.
func (t *claudeTasks) result() { t.results++ }

// end ends a task with status, once. A background task that failed is the
// agent's to handle, so it shows and the step goes on.
func (t *claudeTasks) end(task *claudeTask, status string) []string {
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
	task.status, task.endedAt = status, t.results
	if status == "failed" && task.background {
		return []string{"  failed: " + task.name()}
	}
	return nil
}

// unfinished names the background tasks that never ended, or that Claude Code
// stopped after the agent's last turn. A task stopped before a later turn was
// stopped by the agent, which went on.
func (t *claudeTasks) unfinished() []string {
	var names []string
	for _, id := range t.order {
		task := t.byID[id]
		if task.background && (task.status == "" || task.status == "stopped" && task.endedAt == t.results) {
			names = append(names, task.name())
		}
	}
	return names
}

// name is how the log names a background task: background subagent "…".
func (task *claudeTask) name() string {
	return "background " + task.kind + ` "` + firstLine(task.description, 120) + `"`
}

// taskKind names a task_type: local_agent is a subagent, local_bash a
// command, and local_workflow a workflow.
func taskKind(taskType string) string {
	switch taskType {
	case "local_agent":
		return "subagent"
	case "local_bash":
		return "command"
	case "":
		return "task"
	}
	return strings.ReplaceAll(strings.TrimPrefix(taskType, "local_"), "_", " ")
}
