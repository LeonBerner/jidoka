package harness

import "strconv"

// taskLog follows the tasks Claude Code runs, the subagents and commands its
// stream names by task_id, to tell whether background work was still
// running, or stopped with no turn of the agent to see it, when claude
// exited. claude -p waits for background work after the last turn, and stops
// what is still running at its ceiling, yet exits 0.
type taskLog struct {
	byID  map[string]*task
	order []*task
	// background are the tool calls that asked to run in the background, by
	// tool_use id.
	background map[string]bool
}

type task struct {
	// name is what the task is and does, such as subagent "Fix the retry".
	name       string
	background bool
	// status is how the task ended: completed, failed or stopped. It is
	// empty while the task runs.
	status string
	// unseen says the task ended after the last result, so no turn of the
	// agent took up its end.
	unseen bool
}

func newTaskLog() *taskLog {
	return &taskLog{byID: map[string]*task{}, background: map[string]bool{}}
}

// call notes a tool call that asks to run in the background.
func (l *taskLog) call(b block) {
	if background, _ := b.Input["run_in_background"].(bool); background {
		l.background[b.ID] = true
	}
}

func (l *taskLog) task(id string) *task {
	t, ok := l.byID[id]
	if !ok {
		t = &task{name: "task"}
		l.byID[id] = t
		l.order = append(l.order, t)
	}
	return t
}

// update takes a task_started, task_updated or task_notification event and
// returns the lines it shows. A task Claude Code puts in the background
// itself, which the call's own line cannot say, shows as it goes there, and a
// background task that failed shows as it ends.
func (l *taskLog) update(e event) []string {
	t := l.task(e.TaskID)
	switch e.Subtype {
	case "task_started":
		t.name = taskName(e.TaskType, e.Description)
		if l.background[e.ToolUseID] {
			t.background = true
		} else if e.IsBackgrounded {
			t.background = true
			return []string{"  runs in the background: " + t.name}
		}
	case "task_updated":
		var lines []string
		if e.Patch.IsBackgrounded && !t.background {
			t.background = true
			lines = append(lines, "  moved to the background: "+t.name)
		}
		return append(lines, l.end(t, e.Patch.Status)...)
	case "task_notification":
		return l.end(t, e.Status)
	}
	return nil
}

// end records how a task ended. Claude Code sends a task_updated with the
// end's status at every end, and a task_notification it can leave out; the
// first end counts.
func (l *taskLog) end(t *task, status string) []string {
	switch status {
	case "completed", "failed":
	case "killed", "stopped", "cancelled":
		status = "stopped"
	default:
		return nil
	}
	if t.status != "" {
		return nil
	}
	t.status, t.unseen = status, true
	if t.background && status == "failed" {
		return []string{"  failed: background " + t.name}
	}
	return nil
}

// result marks every end so far as seen: the agent took a turn after it.
func (l *taskLog) result() {
	for _, t := range l.order {
		t.unseen = false
	}
}

// unfinished names the background tasks that did not finish: still running,
// or stopped after the agent's last turn. A task the agent stopped, or that
// failed, during a turn is the agent's to handle.
func (l *taskLog) unfinished() []string {
	var names []string
	for _, t := range l.order {
		if t.background && (t.status == "" || t.status == "stopped" && t.unseen) {
			names = append(names, "background "+t.name)
		}
	}
	return names
}

// taskName says what a task is, from its type, and what it does. Claude
// Code's stream names the type as local_agent, local_bash or local_workflow,
// and claude-agent-acp's updates as shell or workflow.
func taskName(taskType, description string) string {
	kind := "task"
	switch taskType {
	case "local_agent":
		kind = "subagent"
	case "local_bash", "shell":
		kind = "command"
	case "local_workflow", "workflow":
		kind = "workflow"
	}
	if description = firstLine(description, 120); description == "" {
		return kind
	}
	return kind + " " + strconv.Quote(description)
}
