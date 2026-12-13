package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// acpAdapter is how Jidoka starts an agent of the Agent Client Protocol
// (ACP): a program that takes JSON-RPC requests on its stdin and answers on
// its stdout. Through it Jidoka sets the model, approves what the agent asks
// permission for, and reads the agent's messages, tool calls and usage as
// typed updates instead of parsing a harness's own stream. An acp agent's file
// names its program and args; a native harness with an adapter runs through
// the adapter when it is on PATH.
type acpAdapter struct {
	// program is the adapter's program, and args what makes it speak ACP.
	program string
	args    []string
	// title names the harness in the first line of its log.
	title string
	// signIn is the program a person signs in to on the runner, as Jidoka
	// never signs an agent in.
	signIn string
	// appendsSystem says session/new takes the instructions as
	// _meta.systemPrompt.append, to add to the harness's own. Otherwise they
	// go first in the prompt, then the task, as Codex takes them.
	appendsSystem bool
	// modelMeta is the _meta key of a usage_update that names the model.
	modelMeta string
	// executableEnv names the variable that points the adapter at the
	// harness's program on PATH, the one the runner was matched for, in place
	// of the copy the adapter bundles.
	executableEnv string
	// claudeOptions are the Claude Agent SDK options session/new sends as
	// _meta.claudeCode.options.
	claudeOptions map[string]any
	// env is what the adapter gets on top of the runner's environment: the
	// harness's own, as the SDK reads the same variables.
	env []string
}

// acpAdapters are the harnesses that can run through ACP, by harness name.
// Claude Code loads only the runner's own settings, as on its command line.
var acpAdapters = map[string]acpAdapter{
	"claude": {
		program: "claude-agent-acp", title: title("claude"), signIn: "claude", appendsSystem: true, modelMeta: "_claude/model", executableEnv: "CLAUDE_CODE_EXECUTABLE",
		claudeOptions: map[string]any{"settingSources": []string{"user"}}, env: claudeEnv,
	},
}

const (
	// acpVersion is the version of ACP that Jidoka speaks.
	acpVersion = 1
	// acpStderrTail bounds how much of the adapter's stderr a failed turn
	// shows. The adapter logs every phase of a session there.
	acpStderrTail = 8 << 10
	// acpExitWait is how long the adapter has to end its turn once the step
	// is stopped, and to exit once its stdin closes, before it is killed.
	acpExitWait = 5 * time.Second
	// acpAuthRequired is the error code of a request the agent cannot answer
	// until someone signs it in.
	acpAuthRequired = -32000
)

// runACP runs one turn through the adapter at program, pointed at the
// harness's own program at executable when that is set. It writes readable
// lines to stdout, adds the usage the turn reports to usagePath, when set,
// and returns 0 when the agent ended its turn, or 1. The adapter's stderr
// shows only when the turn fails. When ctx ends, the agent is asked to cancel
// its turn and has acpExitWait to stop before it is killed.
func runACP(ctx context.Context, adapter acpAdapter, program, executable string, turn Request, stdout, stderr io.Writer, usagePath string, now func() time.Time) (int, error) {
	alive, kill := context.WithCancel(context.WithoutCancel(ctx))
	defer kill()
	process := exec.CommandContext(alive, program, adapter.args...)
	process.WaitDelay = acpExitWait
	env := slices.Clone(adapter.env)
	if adapter.executableEnv != "" && executable != "" {
		env = append(env, adapter.executableEnv+"="+executable)
	}
	if len(env) > 0 {
		process.Env = append(os.Environ(), env...)
	}
	logs := &tail{limit: acpStderrTail}
	process.Stderr = logs
	in, err := process.StdinPipe()
	if err != nil {
		return 1, err
	}
	out, err := process.StdoutPipe()
	if err != nil {
		return 1, err
	}
	if err := process.Start(); err != nil {
		return 127, err
	}
	cwd, _ := os.Getwd()
	session := &acpSession{
		adapter: adapter,
		encoder: json.NewEncoder(in),
		receive: json.NewDecoder(out),
		now:     now,
		log:     &acpLog{w: stdout, cwd: cwd, modelMeta: adapter.modelMeta, calls: newToolLog(now), open: map[string]*acpToolCall{}, tasks: map[string]*acpTask{}},
	}
	stopWatching := context.AfterFunc(ctx, func() {
		if session.cancel() {
			time.AfterFunc(acpExitWait, kill)
		} else {
			kill()
		}
	})
	stopReason, turnErr := session.run(turn)
	stopWatching()
	failed := turnErr != nil || stopReason != "end_turn"
	if failed && ctx.Err() != nil {
		turnErr = ctx.Err()
	}
	// Text the agent wrote before the turn broke off still shows.
	_ = session.log.flush()
	_ = in.Close()
	exit := time.AfterFunc(acpExitWait, kill)
	_ = process.Wait()
	exit.Stop()
	recordEnd(usagePath, session.log.usage(session.turn != ""), now)
	if !failed {
		return 0, nil
	}
	logs.writeTo(stderr)
	if len(session.refused) > 0 {
		asked := fmt.Sprintf("it asked for %s, which Jidoka does not offer", strings.Join(session.refused, " and "))
		if turnErr == nil {
			turnErr = errors.New(asked)
		} else {
			turnErr = fmt.Errorf("%w; %s", turnErr, asked)
		}
	}
	if turnErr != nil {
		return 1, fmt.Errorf("%s: %w", adapter.program, turnErr)
	}
	return 1, nil
}

// acpSession is one turn's conversation with an ACP agent. It sends one
// request at a time and, while it waits for the answer, handles what the
// agent sends: it approves permission requests, refuses any other request and
// logs session updates.
type acpSession struct {
	adapter acpAdapter
	// sending guards encoder and turn, since cancel sends from the goroutine
	// that sees the step end.
	sending sync.Mutex
	encoder *json.Encoder
	// turn is the session whose prompt has been sent, which cancel stops.
	turn    string
	receive *json.Decoder
	lastID  int
	now     func() time.Time
	log     *acpLog
	// refused are the methods the agent asked the client for, quoted, which
	// a failed turn's error names.
	refused []string
}

// send writes one message to the agent.
func (s *acpSession) send(message rpcRequest) error {
	s.sending.Lock()
	defer s.sending.Unlock()
	return s.encoder.Encode(message)
}

// cancel asks the agent to stop its turn, and says whether one was going.
func (s *acpSession) cancel() bool {
	s.sending.Lock()
	defer s.sending.Unlock()
	if s.turn == "" {
		return false
	}
	_ = s.encoder.Encode(rpcRequest{JSONRPC: "2.0", Method: "session/cancel", Params: map[string]string{"sessionId": s.turn}})
	return true
}

type acpConfigOption struct {
	ID           string `json:"id"`
	Category     string `json:"category"`
	CurrentValue string `json:"currentValue"`
}

type acpText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// acpTokens is the usage a prompt's answer reports.
type acpTokens struct {
	Input       int64 `json:"inputTokens"`
	Output      int64 `json:"outputTokens"`
	CachedRead  int64 `json:"cachedReadTokens"`
	CachedWrite int64 `json:"cachedWriteTokens"`
	Total       int64 `json:"totalTokens"`
}

// run starts a session, sets its model and sends the task. It returns why the
// agent stopped.
func (s *acpSession) run(turn Request) (string, error) {
	var initialized struct {
		ProtocolVersion int `json:"protocolVersion"`
	}
	capabilities := map[string]any{"fs": map[string]bool{"readTextFile": false, "writeTextFile": false}, "terminal": false, "_meta": acpAsyncTasks}
	if err := s.call("initialize", map[string]any{"protocolVersion": acpVersion, "clientCapabilities": capabilities}, &initialized); err != nil {
		return "", fmt.Errorf("initialize: %w", err)
	}
	if initialized.ProtocolVersion != acpVersion {
		return "", fmt.Errorf("it speaks ACP version %d, not %d", initialized.ProtocolVersion, acpVersion)
	}
	meta := map[string]any{}
	prompt := turn.Prompt
	if s.adapter.appendsSystem {
		meta["systemPrompt"] = map[string]string{"append": turn.System}
	} else {
		prompt = turn.System + "\n\n# The task\n\n" + turn.Prompt
	}
	if s.adapter.claudeOptions != nil {
		meta["claudeCode"] = map[string]any{"options": s.adapter.claudeOptions}
	}
	newSession := map[string]any{"cwd": s.log.cwd, "mcpServers": []any{}, "_meta": meta}
	var created struct {
		SessionID     string            `json:"sessionId"`
		ConfigOptions []acpConfigOption `json:"configOptions"`
	}
	if err := s.call("session/new", newSession, &created); err != nil {
		if refusal, ok := errors.AsType[*rpcError](err); ok && refusal.Code == acpAuthRequired {
			return "", fmt.Errorf("sign in to %s on the runner, or set its key in the runner's env: %w", s.adapter.signIn, err)
		}
		return "", fmt.Errorf("start a session: %w", err)
	}
	model, err := s.setModel(created.SessionID, created.ConfigOptions, turn.Model)
	if err != nil {
		return "", err
	}
	// The usage may name the model the agent used, such as the model an
	// alias stands for.
	s.log.model = model
	if err := s.log.write(startLine(s.adapter.title, model)); err != nil {
		return "", err
	}
	s.sending.Lock()
	s.turn = created.SessionID
	s.sending.Unlock()
	at := s.now()
	var answer struct {
		StopReason string     `json:"stopReason"`
		Usage      *acpTokens `json:"usage"`
	}
	if err := s.call("session/prompt", map[string]any{"sessionId": created.SessionID, "prompt": []acpText{{Type: "text", Text: prompt}}}, &answer); err != nil {
		return "", fmt.Errorf("send the task: %w", err)
	}
	s.log.tokens = answer.Usage
	if err := s.log.write(s.log.summary(answer.StopReason, s.now().Sub(at))); err != nil {
		return answer.StopReason, err
	}
	return answer.StopReason, s.log.write(s.log.cutOff()...)
}

// setModel asks for model on the session's model option, when model is set,
// and returns the model the session runs.
func (s *acpSession) setModel(sessionID string, options []acpConfigOption, model string) (string, error) {
	at := slices.IndexFunc(options, func(option acpConfigOption) bool { return option.Category == "model" })
	switch {
	case model == "" && at < 0:
		return "", nil
	case model == "":
		return options[at].CurrentValue, nil
	case at < 0:
		return "", fmt.Errorf("it offers no choice of model, so it cannot run %q", model)
	}
	request := map[string]string{"sessionId": sessionID, "configId": options[at].ID, "value": model}
	if err := s.call("session/set_config_option", request, nil); err != nil {
		return "", fmt.Errorf("set the model to %q: %w", model, err)
	}
	return model, nil
}

// rpcRequest is a JSON-RPC 2.0 message Jidoka sends: a request, or the answer
// to one of the agent's.
type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  any             `json:"params,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// rpcMessage is a JSON-RPC 2.0 message the agent sends: the answer to a
// request, a request of its own, or a notification, which has no id.
type rpcMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// Error is the details the agent gave, when it gave any: the message of an
// internal error says only that.
func (e *rpcError) Error() string {
	var data struct {
		Details string `json:"details"`
	}
	if json.Unmarshal(e.Data, &data) == nil && data.Details != "" {
		return data.Details
	}
	return e.Message
}

// call sends a request and handles what the agent sends until it answers,
// then decodes the answer into result, when result is not nil.
func (s *acpSession) call(method string, params, result any) error {
	s.lastID++
	id := strconv.Itoa(s.lastID)
	if err := s.send(rpcRequest{JSONRPC: "2.0", ID: json.RawMessage(id), Method: method, Params: params}); err != nil {
		return err
	}
	for {
		var message rpcMessage
		if err := s.receive.Decode(&message); err != nil {
			if errors.Is(err, io.EOF) {
				return errors.New("it exited before it answered")
			}
			return err
		}
		switch {
		case message.Method != "":
			if err := s.handle(message); err != nil {
				return err
			}
		case string(message.ID) == id && message.Error != nil:
			return message.Error
		case string(message.ID) == id && result != nil:
			return json.Unmarshal(message.Result, result)
		case string(message.ID) == id:
			return nil
		}
	}
}

// handle takes a notification or request from the agent. It approves a
// permission request and refuses any other request, since Jidoka offers the
// agent no files or terminals of its own.
func (s *acpSession) handle(message rpcMessage) error {
	if len(message.ID) == 0 || string(message.ID) == "null" {
		var notification struct {
			Update acpUpdate `json:"update"`
		}
		if message.Method == "session/update" && json.Unmarshal(message.Params, &notification) == nil {
			return s.log.update(notification.Update)
		}
		return nil
	}
	reply := rpcRequest{JSONRPC: "2.0", ID: message.ID}
	if message.Method == "session/request_permission" {
		reply.Result = approve(message.Params)
	} else {
		reply.Error = &rpcError{Code: -32601, Message: "Method not found"}
		if method := strconv.Quote(message.Method); !slices.Contains(s.refused, method) {
			s.refused = append(s.refused, method)
		}
	}
	return s.send(reply)
}

// approve picks the option that allows the call once, and allows it always
// only when the agent offers nothing else: claude-agent-acp saves an always
// rule to the settings in the workspace, where a commit could pick it up.
func approve(params json.RawMessage) any {
	var request struct {
		Options []struct {
			OptionID string `json:"optionId"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	_ = json.Unmarshal(params, &request)
	for _, kind := range []string{"allow_once", "allow_always"} {
		for _, option := range request.Options {
			if option.Kind == kind {
				return map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": option.OptionID}}
			}
		}
	}
	return map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}
}

// acpUpdate is the update in a session/update notification. Which fields it
// has depends on its sessionUpdate.
type acpUpdate struct {
	SessionUpdate string `json:"sessionUpdate"`
	// agent_message_chunk
	MessageID string          `json:"messageId"`
	Content   json.RawMessage `json:"content"`
	// tool_call and tool_call_update. Name is the harness's own name for the
	// tool, which claude-agent-acp adds to ACP's kind.
	ToolCallID string          `json:"toolCallId"`
	Name       string          `json:"name"`
	Title      string          `json:"title"`
	Kind       string          `json:"kind"`
	Status     string          `json:"status"`
	RawInput   json.RawMessage `json:"rawInput"`
	RawOutput  json.RawMessage `json:"rawOutput"`
	// async_task_spawned and async_task_state_update: background work, such
	// as a shell command, that claude-agent-acp reports to a client that
	// declares acpAsyncTasks. State is running, completed, failed or stopped.
	AsyncTaskID string `json:"asyncTaskId"`
	TaskType    string `json:"taskType"`
	Description string `json:"description"`
	State       string `json:"state"`
	// usage_update. Cost is what the session has cost so far.
	Cost *struct {
		Amount   float64 `json:"amount"`
		Currency string  `json:"currency"`
	} `json:"cost"`
	Meta map[string]json.RawMessage `json:"_meta"`
}

// acpLog turns an ACP agent's session updates into readable lines, as a
// formatter does with a harness's stream, and keeps what the turn reports for
// its usage.
type acpLog struct {
	w         io.Writer
	cwd       string
	modelMeta string
	calls     *toolLog
	// open are the tool calls that have not ended, by id.
	open map[string]*acpToolCall
	// tasks are the background tasks that have not ended, by id, in taskOrder.
	tasks     map[string]*acpTask
	taskOrder []string
	// message is the agent's message so far. It shows when it ends.
	messageID string
	message   strings.Builder
	// cost is what the last usage_update said, and tokens what the prompt's
	// answer said. model is the session's model, or the one the last
	// usage_update named.
	cost   *float64
	model  string
	tokens *acpTokens
}

type acpToolCall struct {
	name, title, kind string
	// shown is whether the call's action line is written.
	shown bool
}

func (l *acpLog) update(u acpUpdate) error {
	switch u.SessionUpdate {
	case "agent_message_chunk":
		var content acpText
		if json.Unmarshal(u.Content, &content) != nil || content.Type != "text" {
			return nil
		}
		if u.MessageID != l.messageID {
			if err := l.flush(); err != nil {
				return err
			}
			l.messageID = u.MessageID
		}
		l.message.WriteString(content.Text)
	case "tool_call", "tool_call_update":
		return l.toolCall(u)
	case "async_task_spawned", "async_task_state_update":
		l.task(u)
	case "usage_update":
		if u.Cost != nil && (u.Cost.Currency == "USD" || u.Cost.Currency == "") {
			l.cost = &u.Cost.Amount
		}
		var model string
		if l.modelMeta != "" && json.Unmarshal(u.Meta[l.modelMeta], &model) == nil && model != "" {
			l.model = model
		}
	}
	return nil
}

// toolCall shows a call once its input is known, as the input names what it
// does, or when it ends without one. A call still pending may have only part
// of its input, under a title that stands in for the one to come, so it
// shows once it is no longer pending.
func (l *acpLog) toolCall(u acpUpdate) error {
	call, ok := l.open[u.ToolCallID]
	if !ok {
		if u.SessionUpdate != "tool_call" {
			return nil
		}
		call = &acpToolCall{name: u.Name}
		if call.name == "" {
			call.name = u.Kind
		}
		l.open[u.ToolCallID] = call
		l.calls.begin(u.ToolCallID, call.name)
	}
	if u.Title != "" {
		call.title = u.Title
	}
	if u.Kind != "" {
		call.kind = u.Kind
	}
	ended := u.Status == "completed" || u.Status == "failed"
	var lines []string
	if !call.shown && (hasInput(u.RawInput) && u.Status != "pending" || ended) {
		call.shown = true
		lines = append(lines, ActionPrefix+l.action(call))
	}
	if ended {
		delete(l.open, u.ToolCallID)
		l.calls.end(u.ToolCallID, u.Status == "failed")
	}
	if u.Status == "failed" {
		var output string
		if json.Unmarshal(u.RawOutput, &output) != nil || strings.TrimSpace(output) == "" {
			output = l.title(call)
		}
		lines = append(lines, "  failed: "+firstLine(output, 200))
	}
	return l.write(lines...)
}

// acpAsyncTasks is the _meta of the client's capabilities that asks
// claude-agent-acp for the lifecycle of background work, which it sends only
// to a client of the JetBrains AIR extension that declares asyncTasks. Other
// agents ignore it.
var acpAsyncTasks = map[string]any{"jetbrains": map[string]any{"air": map[string]any{"version": 1, "capabilities": []string{"asyncTasks"}}}}

// acpTask is background work the agent reported, such as a shell command,
// that has not ended.
type acpTask struct {
	taskType, description string
}

// task tracks background work from its spawn to its end.
func (l *acpLog) task(u acpUpdate) {
	if u.AsyncTaskID == "" {
		return
	}
	switch u.State {
	case "completed", "failed", "stopped":
		if _, open := l.tasks[u.AsyncTaskID]; open {
			delete(l.tasks, u.AsyncTaskID)
			l.taskOrder = slices.DeleteFunc(l.taskOrder, func(id string) bool { return id == u.AsyncTaskID })
		}
		return
	}
	if u.SessionUpdate != "async_task_spawned" {
		return
	}
	if _, open := l.tasks[u.AsyncTaskID]; !open {
		l.taskOrder = append(l.taskOrder, u.AsyncTaskID)
	}
	l.tasks[u.AsyncTaskID] = &acpTask{taskType: u.TaskType, description: u.Description}
}

// cutOff names the background work still running when the turn ended, which
// stops with the agent. A dev server left running is normal, so it fails
// nothing.
func (l *acpLog) cutOff() []string {
	var lines []string
	for _, id := range l.taskOrder {
		task := l.tasks[id]
		kind := "task"
		switch task.taskType {
		case "shell":
			kind = "command"
		case "workflow":
			kind = "workflow"
		}
		lines = append(lines, fmt.Sprintf("Cut off: background %s %q was still running when the turn ended", kind, firstLine(l.unlinked(task.description), 120)))
	}
	return lines
}

// unlinked is text with paths in the workspace made relative.
func (l *acpLog) unlinked(text string) string {
	if l.cwd == "" {
		return text
	}
	return strings.ReplaceAll(text, l.cwd+"/", "")
}

func hasInput(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && !bytes.Equal(raw, []byte("null")) && !bytes.Equal(raw, []byte("{}"))
}

// title is a call's title with paths in the workspace made relative.
func (l *acpLog) title(call *acpToolCall) string { return l.unlinked(call.title) }

// action names a call as the formatters do. A command's title is the command.
func (l *acpLog) action(call *acpToolCall) string {
	title := firstLine(l.title(call), 160)
	switch {
	case call.kind == "execute":
		return "Run " + title
	case title == "":
		return "Use " + call.name
	}
	return title
}

// summary is the last line of the turn. It says so when the agent reported no
// cost, which is not a cost of nothing.
func (l *acpLog) summary(stopReason string, took time.Duration) string {
	summary := "Finished in " + took.Round(time.Second).String()
	if stopReason != "end_turn" {
		summary = "Stopped (" + stopReason + ") after " + took.Round(time.Second).String()
	}
	switch {
	case l.cost == nil:
		summary += ", cost unknown"
	case *l.cost > 0:
		summary += fmt.Sprintf(", $%.2f", *l.cost)
	}
	return summary
}

// write shows lines after the message they follow.
func (l *acpLog) write(lines ...string) error {
	if len(lines) == 0 {
		return nil
	}
	if err := l.flush(); err != nil {
		return err
	}
	for _, line := range lines {
		if _, err := fmt.Fprintln(l.w, unlinkFiles(l.cwd, line)); err != nil {
			return err
		}
	}
	return nil
}

// flush shows the message so far.
func (l *acpLog) flush() error {
	text := strings.TrimSpace(l.message.String())
	l.message.Reset()
	if text == "" {
		return nil
	}
	_, err := fmt.Fprintln(l.w, unlinkFiles(l.cwd, text))
	return err
}

// usage is what the turn reported: the tokens only from the prompt's answer,
// and the cost only from the last usage_update. A turn whose task was sent
// and that reported no cost has an unknown cost, with or without tokens, so
// it never reads as free. A turn that broke off keeps the cost it reported.
func (l *acpLog) usage(sent bool) *Usage {
	usage := &Usage{Model: l.model, CostUnknown: sent && l.cost == nil}
	if t := l.tokens; t != nil {
		usage.Tokens = t.Total
		if usage.Tokens == 0 {
			usage.Tokens = t.Input + t.Output + t.CachedRead + t.CachedWrite
		}
		usage.Input, usage.Output = tokens(t.Input+t.CachedRead+t.CachedWrite), tokens(t.Output)
	}
	if l.cost != nil {
		usage.Cost = *l.cost
	}
	return l.calls.into(usage)
}

// tail keeps the last limit bytes written to it.
type tail struct {
	limit int
	data  []byte
	cut   bool
}

func (t *tail) Write(p []byte) (int, error) {
	t.data = append(t.data, p...)
	if over := len(t.data) - t.limit; over > 0 {
		t.data = t.data[:copy(t.data, t.data[over:])]
		t.cut = true
	}
	return len(p), nil
}

// writeTo writes what it kept, from the first whole line.
func (t *tail) writeTo(w io.Writer) {
	data := t.data
	if t.cut {
		if _, rest, found := bytes.Cut(data, []byte("\n")); found {
			data = rest
		}
	}
	_, _ = w.Write(data)
}
