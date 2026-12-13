package harness

import "encoding/json"

// Through claude-agent-acp, the turn ends once the background subagents it
// started have ended, but a shell command the agent started in the
// background may run on. The adapter exits when Jidoka closes its stdin, and
// the command with it. A command left running, such as a dev server, is
// normal, so acpLog only names it.

// backgroundCall notes a shell command that runs in the background: its call
// asked for the background, or Claude Code moved it there and its result
// names the task.
func (l *acpLog) backgroundCall(u acpUpdate) {
	var input struct {
		Command    string `json:"command"`
		Background bool   `json:"run_in_background"`
	}
	_ = json.Unmarshal(u.RawInput, &input)
	var meta struct {
		ToolResponse struct {
			BackgroundTaskID string `json:"backgroundTaskId"`
		} `json:"toolResponse"`
	}
	_ = json.Unmarshal(u.Meta["claudeCode"], &meta)
	command, known := l.background[u.ToolCallID]
	if !known {
		if !input.Background && meta.ToolResponse.BackgroundTaskID == "" {
			return
		}
		command = &acpBackground{}
		l.background[u.ToolCallID] = command
		l.backgroundOrder = append(l.backgroundOrder, u.ToolCallID)
	}
	if input.Command != "" {
		command.command = input.Command
	} else if call := l.open[u.ToolCallID]; command.command == "" && call != nil {
		command.command = l.title(call)
	}
	if id := meta.ToolResponse.BackgroundTaskID; id != "" {
		l.tasks[id] = u.ToolCallID
	}
}

// asyncTask follows the adapter's async tasks, which say when background
// work ends, to a client that asks for them.
func (l *acpLog) asyncTask(u acpUpdate) {
	if u.ToolCallID != "" && u.AsyncTaskID != "" {
		l.tasks[u.AsyncTaskID] = u.ToolCallID
	}
	switch u.State {
	case "completed", "failed", "stopped":
		if command := l.background[l.tasks[u.AsyncTaskID]]; command != nil {
			command.ended = true
		}
	}
}

// cutOff names the background shell commands not known to have ended, which
// stop with the adapter once the turn ends.
func (l *acpLog) cutOff() []string {
	var lines []string
	for _, id := range l.backgroundOrder {
		if command := l.background[id]; !command.ended {
			lines = append(lines, `  cut off: background shell command "`+firstLine(command.command, 160)+`"`)
		}
	}
	return lines
}
