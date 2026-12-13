package harness

import "strconv"

// claudeTasks follows the tasks Claude Code reports in its stream: the
// subagents, shell commands, workflows and watches it runs beside the main
// conversation. task_started opens a task, and task_notification or a
// task_updated patch with an end status closes it; Claude Code may send only
// the patch. A task in the background can outlive the agent's turn, and
// claude --print stops what is still running at its wait ceiling, and still
// exits 0, so the formatter fails a run whose background work did not end.
type claudeTasks struct {
	tasks map[string]*claudeTask
	// order is the task ids as they started, so lines come in that order.
	order []string
	// backgroundCalls are the tool calls that asked to run in the
	// background, by id.
	backgroundCalls map[string]bool
	// results counts the result events so far.
	results int
}

type claudeTask struct {
	description, taskType string
	background            bool
	// status is how the task ended, or "" while it runs. A task that was
	// killed is stopped.
	status string
	// endedAt is the number of results before the task ended. A stop no
	// result follows came after the agent's last turn.
	endedAt int
}

func newClaudeTasks() *claudeTasks {
	return &claudeTasks{tasks: map[string]*claudeTask{}, backgroundCalls: map[string]bool{}}
}

// call notes a tool call that asked to run in the background.
func (t *claudeTasks) call(b block) {
	if background, _ := b.Input["run_in_background"].(bool); background && b.ID != "" {
		t.backgroundCalls[b.ID] = true
	}
}

// update takes a task event, and returns the lines it shows and whether it was
// one.
func (t *claudeTasks) update(e event) ([]string, bool) {
	switch e.Subtype {
	case "task_started":
		return t.started(e), true
	case "task_notification":
		return t.ended(e.TaskID, e.Status), true
	case "task_updated":
		var lines []string
		if task := t.tasks[e.TaskID]; task != nil && e.Patch.IsBackgrounded != nil && *e.Patch.IsBackgrounded && !task.background {
			task.background = true
			lines = append(lines, "  moved to the background: "+task.what())
		}
		switch e.Patch.Status {
		case "completed", "failed", "stopped", "killed":
			lines = append(lines, t.ended(e.TaskID, e.Patch.Status)...)
		}
		return lines, true
	}
	return nil, false
}

// started opens a task. A task that starts again, as a resumed subagent does,
// runs again.
func (t *claudeTasks) started(e event) []string {
	if e.TaskID == "" {
		return nil
	}
	task, known := t.tasks[e.TaskID]
	if !known {
		task = &claudeTask{}
		t.tasks[e.TaskID] = task
		t.order = append(t.order, e.TaskID)
	}
	if e.Description != "" {
		task.description = e.Description
	}
	if e.TaskType != "" {
		task.taskType = e.TaskType
	}
	task.status = ""
	asked := t.backgroundCalls[e.ToolUseID]
	switch {
	case e.IsBackgrounded != nil:
		task.background = *e.IsBackgrounded || asked
	case asked:
		task.background = true
	default:
		// Claude Code marks only subagents and shell commands; any other
		// task it names runs only in the background.
		task.background = task.taskType != "" && task.taskType != "local_agent" && task.taskType != "local_bash"
	}
	// A subagent or command its call did not send to the background, such as
	// one whose definition runs it there, shows under its call's line.
	if task.background && !asked && !known && (task.taskType == "local_agent" || task.taskType == "local_bash") {
		return []string{"  moved to the background: " + task.what()}
	}
	return nil
}

// ended closes a task with status, once. A background task that failed while
// the agent went on is the agent's to handle, so it only shows.
func (t *claudeTasks) ended(id, status string) []string {
	task := t.tasks[id]
	if task == nil || task.status != "" || status == "" {
		return nil
	}
	if status == "killed" {
		status = "stopped"
	}
	task.status, task.endedAt = status, t.results
	if status == "failed" && task.background {
		return []string{"  failed: " + task.name()}
	}
	return nil
}

// unfinished names the background tasks that never ended, or that were
// stopped after the agent's last turn, which is how claude --print stops what
// is still running when it is done waiting.
func (t *claudeTasks) unfinished() []string {
	var names []string
	for _, id := range t.order {
		task := t.tasks[id]
		if task.background && (task.status == "" || task.status == "stopped" && task.endedAt == t.results) {
			names = append(names, task.name())
		}
	}
	return names
}

// name says what a background task is: `background subagent "Implement the
// fix"`.
func (task *claudeTask) name() string { return "background " + task.what() }

// what says what a task is: `subagent "Implement the fix"`.
func (task *claudeTask) what() string {
	kind := "task"
	switch task.taskType {
	case "local_agent":
		kind = "subagent"
	case "local_bash":
		kind = "command"
	case "local_workflow":
		kind = "workflow"
	case "local_monitor":
		kind = "watch"
	}
	if task.description == "" {
		return kind
	}
	return kind + " " + strconv.Quote(firstLine(task.description, 120))
}
