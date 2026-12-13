package harness

// claudeTask is work Claude Code runs beside the agent's turn: a subagent, a
// shell command or a workflow, which it reports from start to end in its
// stream.
type claudeTask struct {
	description, taskType string
	// background says the turn did not wait for it: it started in the
	// background or moved there.
	background bool
	// ended says Claude Code said the task ended, with status, or that it
	// left the background tasks without saying how. results counts the
	// agent's turns that had ended by then.
	ended   bool
	status  string
	results int
}

// label names a background task in the log, as in background subagent
// "Implement the retry".
func (t *claudeTask) label() string {
	kind := map[string]string{"local_agent": "subagent", "local_bash": "shell", "local_workflow": "workflow"}[t.taskType]
	if kind == "" {
		kind = "task"
	}
	return "background " + kind + ` "` + firstLine(t.description, 120) + `"`
}

// claudeTasks follows the tasks of one Claude Code stream: task_started opens
// one, task_updated may move it to the background, and task_notification
// closes it with completed, failed or stopped. Ambient tasks, Claude Code's
// own housekeeping, are not the agent's work and are left out.
type claudeTasks struct {
	byID map[string]*claudeTask
	// order is the task ids in the order they started.
	order []string
	// byCall are the tasks by the tool call that started them.
	byCall map[string]*claudeTask
	// results counts the result events so far, one per turn that ended.
	results int
}

func newClaudeTasks() *claudeTasks {
	return &claudeTasks{byID: map[string]*claudeTask{}, byCall: map[string]*claudeTask{}}
}

// read takes one event and returns the lines it shows: a background task
// that failed. The agent went on after it, so it is the agent's to handle.
func (ts *claudeTasks) read(e event) []string {
	if e.Type == "result" {
		ts.results++
		return nil
	}
	if e.Type != "system" {
		return nil
	}
	task := ts.byID[e.TaskID]
	switch e.Subtype {
	case "task_started":
		if e.TaskID == "" || e.Ambient || e.SkipTranscript || task != nil {
			return nil
		}
		task = &claudeTask{description: e.Description, taskType: e.TaskType, background: e.IsBackgrounded}
		ts.byID[e.TaskID] = task
		ts.order = append(ts.order, e.TaskID)
		if e.ToolUseID != "" {
			ts.byCall[e.ToolUseID] = task
		}
	case "task_updated":
		if task != nil && e.Patch.IsBackgrounded != nil {
			task.background = *e.Patch.IsBackgrounded
		}
	case "task_notification":
		if task == nil || task.ended {
			return nil
		}
		task.ended, task.status, task.results = true, e.Status, ts.results
		if task.background && e.Status == "failed" {
			return []string{"  failed: " + task.label()}
		}
	case "background_tasks_changed":
		// The set of background tasks still running. A task can leave it
		// with no notification, as when its process ends.
		live := map[string]bool{}
		for _, t := range e.Tasks {
			live[t.TaskID] = true
		}
		for id, task := range ts.byID {
			if task.background && !task.ended && !live[id] {
				task.ended, task.results = true, ts.results
			}
		}
	}
	return nil
}

// unfinished says what the agent left running when its last turn ended and
// did not finish: a background task that never ended, or that Claude Code
// stopped after that turn. A task stopped before then was stopped during the
// agent's turn, which went on without it.
func (ts *claudeTasks) unfinished() []string {
	var lines []string
	for _, id := range ts.order {
		task := ts.byID[id]
		if task.background && (!task.ended || task.status == "stopped" && task.results == ts.results) {
			lines = append(lines, "Stopped: "+task.label()+" did not finish")
		}
	}
	return lines
}

// waitsFor says whether an event starts a subagent that may run in the
// background and Claude Code has not yet said whether it does.
func (ts *claudeTasks) waitsFor(e event) bool {
	for _, b := range e.Message.Content {
		if _, asked := b.Input["run_in_background"].(bool); isSubagentCall(b) && !asked && ts.byCall[b.ID] == nil {
			return true
		}
	}
	return false
}

// inBackground says whether a call started a subagent in the background: it
// asked to, or Claude Code started it there.
func (ts *claudeTasks) inBackground(b block) bool {
	if asked, ok := b.Input["run_in_background"].(bool); ok {
		return asked
	}
	task := ts.byCall[b.ID]
	return task != nil && task.background
}

func isSubagentCall(b block) bool {
	return b.Type == "tool_use" && (b.Name == "Agent" || b.Name == "Task")
}
