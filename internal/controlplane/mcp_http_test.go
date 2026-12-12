package controlplane

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1mcp"
	"github.com/LeonBerner/jidoka/internal/identity"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func (f *fixture) mcpCall(t *testing.T, token string, payload any) (*http.Response, []byte) {
	t.Helper()
	return f.call(t, http.MethodPost, "/mcp", token, payload)
}

// mcpTool calls a tool over /mcp and returns its result. A tool that fails is a
// result with IsError set, not a failure of the test.
func (f *fixture) mcpTool(t *testing.T, token, name string, args map[string]any) mcpCallResult {
	t.Helper()
	resp, body := f.mcpCall(t, token, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params":  map[string]any{"name": name, "arguments": args},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("MCP tools/call %s: status = %d: %s", name, resp.StatusCode, body)
	}
	var rpc struct {
		Error  *jsonRPCError  `json:"error"`
		Result *mcpCallResult `json:"result"`
	}
	if err := json.Unmarshal(body, &rpc); err != nil {
		t.Fatalf("decode RPC response: %v: %s", err, body)
	}
	if rpc.Error != nil {
		t.Fatalf("unexpected JSON-RPC error for %s: %+v", name, rpc.Error)
	}
	if rpc.Result == nil || len(rpc.Result.Content) == 0 {
		t.Fatalf("empty result for %s: %s", name, body)
	}
	return *rpc.Result
}

// mcpOutput reads the response message out of a tool's result.
func mcpOutput[M proto.Message](t *testing.T, result mcpCallResult, message M) M {
	t.Helper()
	if result.IsError {
		t.Fatalf("tool error: %s", result.Content[0].Text)
	}
	if err := protojson.Unmarshal([]byte(result.Content[0].Text), message); err != nil {
		t.Fatalf("result is not a %T: %v: %s", message, err, result.Content[0].Text)
	}
	return message
}

// mcpFailure is the text of a tool error, and fails the test when the call
// succeeded.
func mcpFailure(t *testing.T, result mcpCallResult) string {
	t.Helper()
	if !result.IsError {
		t.Fatalf("tool call succeeded, want an error: %s", result.Content[0].Text)
	}
	return result.Content[0].Text
}

func TestMCPHandshakeAndProtocol(t *testing.T) {
	f := newFixture(t)
	runToken := f.newScopedToken(t, "grokbot", identity.ScopeRun)

	// initialize negotiates protocol version and exposes tools capability.
	resp, body := f.mcpCall(t, runToken, map[string]any{
		"jsonrpc": "2.0",
		"id":      "init-1",
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "grokbot", "version": "1.0"},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("initialize status = %d: %s", resp.StatusCode, body)
	}
	var initResp struct {
		ID     string `json:"id"`
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
			ServerInfo      struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"serverInfo"`
			Capabilities struct {
				Tools map[string]any `json:"tools"`
			} `json:"capabilities"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &initResp); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if initResp.ID != "init-1" || initResp.Result.ProtocolVersion != "2025-03-26" || initResp.Result.ServerInfo.Name != "jidoka" || initResp.Result.ServerInfo.Version != "v1.2.3" || initResp.Result.Capabilities.Tools == nil {
		t.Fatalf("init = %+v", initResp)
	}

	// notifications/initialized returns 202 Accepted with no body.
	resp, body = f.mcpCall(t, runToken, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	if resp.StatusCode != http.StatusAccepted || len(bytes.TrimSpace(body)) != 0 {
		t.Fatalf("notification status = %d, body = %q", resp.StatusCode, body)
	}

	// ping succeeds.
	resp, body = f.mcpCall(t, runToken, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "ping"})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"result":{}`) {
		t.Fatalf("ping = %d: %s", resp.StatusCode, body)
	}

	// Unknown method returns -32601; unknown tool returns -32602.
	resp, body = f.mcpCall(t, runToken, map[string]any{"jsonrpc": "2.0", "id": 4, "method": "nope/method"})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), fmt.Sprintf(`"code":%d`, jsonRPCMethodNotFound)) {
		t.Fatalf("unknown method = %d: %s", resp.StatusCode, body)
	}
	resp, body = f.mcpCall(t, runToken, map[string]any{"jsonrpc": "2.0", "id": 5, "method": "tools/call", "params": map[string]any{"name": "delete_everything"}})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), fmt.Sprintf(`"code":%d`, jsonRPCInvalidParams)) {
		t.Fatalf("unknown tool = %d: %s", resp.StatusCode, body)
	}

	// A batch answers every request and stays silent for a notification.
	resp, body = f.mcpCall(t, runToken, []map[string]any{
		{"jsonrpc": "2.0", "id": 10, "method": "ping"},
		{"jsonrpc": "2.0", "method": "notifications/initialized"},
		{"jsonrpc": "2.0", "id": 11, "method": "tools/list"},
	})
	var replies []jsonRPCResponse
	if err := json.Unmarshal(body, &replies); err != nil || resp.StatusCode != http.StatusOK || len(replies) != 2 {
		t.Fatalf("batch = %d: %s, err = %v", resp.StatusCode, body, err)
	}

	// GET /mcp returns 405 Method Not Allowed when authenticated.
	if resp, _ = f.call(t, http.MethodGet, "/mcp", runToken, nil); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp status = %d, want 405", resp.StatusCode)
	}
}

func TestMCPRefusesCallersWithoutAUsableBearerToken(t *testing.T) {
	f := newFixture(t)
	runnerToken := f.newToken(t, "vm-runner", identity.RoleRunner)
	revoked := f.newScopedToken(t, "grokbot", identity.ScopeRun)
	if err := f.identity.RevokeToken(t.Context(), "grokbot"); err != nil {
		t.Fatal(err)
	}
	list := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}

	for name, test := range map[string]struct {
		token string
		want  int
	}{
		"no token":      {"", http.StatusUnauthorized},
		"unknown token": {"jd_nope", http.StatusUnauthorized},
		"revoked token": {revoked, http.StatusUnauthorized},
		"runner token":  {runnerToken, http.StatusForbidden},
	} {
		if resp, body := f.mcpCall(t, test.token, list); resp.StatusCode != test.want {
			t.Errorf("%s: status = %d, want %d: %s", name, resp.StatusCode, test.want, body)
		}
	}

	// A session cookie alone does not authenticate /mcp.
	request, err := http.NewRequest(http.MethodPost, f.http.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: f.token})
	response, err := f.http.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("cookie auth on /mcp = %d, want 401", response.StatusCode)
	}
}

// The tool list is the contract: one tool for each method that opts in, named
// after the method, taking the fields of its request.
func TestMCPToolListIsTheContract(t *testing.T) {
	type contractTool struct {
		procedure string
		fields    []string
		readOnly  bool
	}
	want := map[string]contractTool{}
	protoregistry.GlobalFiles.RangeFilesByPackage("jidoka.v1", func(file protoreflect.FileDescriptor) bool {
		for i := range file.Services().Len() {
			service := file.Services().Get(i)
			for j := range service.Methods().Len() {
				method := service.Methods().Get(j)
				options, _ := method.Options().(*descriptorpb.MethodOptions)
				if !proto.GetExtension(options, jidokav1.E_McpTool).(bool) {
					continue
				}
				var fields []string
				for k := range method.Input().Fields().Len() {
					fields = append(fields, string(method.Input().Fields().Get(k).Name()))
				}
				slices.Sort(fields)
				name := strings.ToLower(regexp.MustCompile(`([a-z0-9])([A-Z])`).ReplaceAllString(string(method.Name()), "${1}_${2}"))
				want[name] = contractTool{
					procedure: "/" + string(service.FullName()) + "/" + string(method.Name()),
					fields:    fields,
					readOnly:  options.GetIdempotencyLevel() == descriptorpb.MethodOptions_NO_SIDE_EFFECTS,
				}
			}
		}
		return true
	})
	if len(want) == 0 {
		t.Fatal("no method of the contract opts in to MCP")
	}

	f := newFixture(t)
	_, body := f.mcpCall(t, f.newScopedToken(t, "watcher", identity.ScopeRead), map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	var reply struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				InputSchema struct {
					Type                 string                     `json:"type"`
					Properties           map[string]json.RawMessage `json:"properties"`
					AdditionalProperties bool                       `json:"additionalProperties"`
				} `json:"inputSchema"`
				Annotations struct {
					ReadOnlyHint bool `json:"readOnlyHint"`
				} `json:"annotations"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		t.Fatalf("%v: %s", err, body)
	}

	listed := map[string]bool{}
	for _, tool := range reply.Result.Tools {
		expected, ok := want[tool.Name]
		if !ok {
			t.Errorf("tools/list offers %s, which no method of the contract opts in", tool.Name)
			continue
		}
		listed[tool.Name] = true
		properties := make([]string, 0, len(tool.InputSchema.Properties))
		for name := range tool.InputSchema.Properties {
			properties = append(properties, name)
		}
		slices.Sort(properties)
		if !slices.Equal(properties, expected.fields) {
			t.Errorf("%s takes %v, its request has %v", tool.Name, properties, expected.fields)
		}
		if tool.InputSchema.Type != "object" || tool.InputSchema.AdditionalProperties {
			t.Errorf("%s input schema = %+v, want a closed object", tool.Name, tool.InputSchema)
		}
		if tool.Annotations.ReadOnlyHint != expected.readOnly {
			t.Errorf("%s readOnlyHint = %v, want %v", tool.Name, tool.Annotations.ReadOnlyHint, expected.readOnly)
		}
		if tool.Description == "" {
			t.Errorf("%s has no description", tool.Name)
		}
		index := slices.IndexFunc(jidokav1mcp.Tools, func(generated jidokav1mcp.Tool) bool { return generated.Name == tool.Name })
		if index < 0 {
			t.Errorf("%s is not in jidokav1mcp.Tools", tool.Name)
		} else if got := jidokav1mcp.Tools[index].Procedure; got != expected.procedure {
			t.Errorf("%s runs %s, want %s", tool.Name, got, expected.procedure)
		}
	}
	for name := range want {
		if !listed[name] {
			t.Errorf("tools/list does not offer %s", name)
		}
	}
}

// docs/mcp.md lists the tools by name, and no tool is missing from it.
func TestMCPDocListsEveryTool(t *testing.T) {
	page, err := os.ReadFile("../../docs/mcp.md")
	if err != nil {
		t.Fatal(err)
	}
	var documented []string
	for _, row := range regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\|").FindAllStringSubmatch(string(page), -1) {
		documented = append(documented, row[1])
	}
	var generated []string
	for _, tool := range jidokav1mcp.Tools {
		generated = append(generated, tool.Name)
	}
	slices.Sort(documented)
	slices.Sort(generated)
	if !slices.Equal(documented, generated) {
		t.Fatalf("docs/mcp.md lists tools %v, the contract has %v", documented, generated)
	}
}

// Every tool runs the Connect procedure it is generated from, as the token that
// called it, so a call means what the same call to /api means.
func TestMCPToolsRunTheConnectProcedures(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	var audit bytes.Buffer
	f.server.auditLog = newAuditLogger(&audit)
	run := f.newScopedToken(t, "grokbot", identity.ScopeRun)
	read := f.newScopedToken(t, "watcher", identity.ScopeRead)

	// create_job starts a job that records MCP as its source, and a repeated key
	// finds it.
	arguments := map[string]any{"key": "slack:C1:100", "repository": "owner/repo", "prompt": "Add MCP support\n\nInclude scope checks."}
	created := mcpOutput(t, f.mcpTool(t, run, "create_job", arguments), &jidokav1.CreateJobResponse{})
	if !created.Created || created.Job.Source != jobstore.OriginMCP || created.Job.CreatedBy != "grokbot" || created.Job.State != jidokav1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("created = %v", created)
	}
	jobID := created.Job.Id
	if again := mcpOutput(t, f.mcpTool(t, run, "create_job", arguments), &jidokav1.CreateJobResponse{}); again.Created || again.Job.Id != jobID {
		t.Fatalf("repeated = %v", again)
	}
	if record, err := f.store.Job(t.Context(), jobID); err != nil || record.Origin != jobstore.OriginMCP {
		t.Fatalf("stored job = %+v, err = %v", record, err)
	}
	// A call to the same procedure with the same token is not MCP.
	if direct, err := f.createJob(t, run, promptJob("direct")); err != nil || direct.Job.Source != jobstore.OriginAPI {
		t.Fatalf("direct = %v, err = %v", direct, err)
	}

	// get_job and list_jobs answer as their procedures do.
	got := mcpOutput(t, f.mcpTool(t, read, "get_job", map[string]any{"job_id": jobID}), &jidokav1.GetJobResponse{})
	if got.Job.Id != jobID || got.Job.Repository != "owner/repo" {
		t.Fatalf("get_job = %v", got)
	}
	// The text is compact JSON, the same on every call.
	if text := f.mcpTool(t, read, "get_job", map[string]any{"job_id": jobID}).Content[0].Text; !strings.HasPrefix(text, `{"job":{"id":"`+jobID+`","title"`) {
		t.Fatalf("get_job text = %s", text)
	}
	listed := mcpOutput(t, f.mcpTool(t, read, "list_jobs", map[string]any{"source": "mcp", "states": []string{"JOB_STATE_QUEUED"}}), &jidokav1.ListJobsResponse{})
	if len(listed.Jobs) != 1 || listed.Jobs[0].Id != jobID {
		t.Fatalf("list_jobs = %v", listed)
	}

	// get_run_output reads what the job's run printed, as text.
	advance(t, f.server.engine, jobID)
	runRequest := f.mustNextRun(t, f.token, stepsHello)
	if runRequest.JobID != jobID {
		t.Fatalf("given run %+v for job %s", runRequest, jobID)
	}
	f.ingest(t, runRequest.RunID, stepEvent(1, "work"), outputEvent(2, "stdout", "Cloning owner/repo...\n"))
	withRun := mcpOutput(t, f.mcpTool(t, read, "get_job", map[string]any{"job_id": jobID}), &jidokav1.GetJobResponse{})
	if len(withRun.Runs) != 1 || withRun.Runs[0].Id != runRequest.RunID {
		t.Fatalf("runs = %v", withRun.Runs)
	}
	output := mcpOutput(t, f.mcpTool(t, read, "get_run_output", map[string]any{"run_id": withRun.Runs[0].Id}), &jidokav1.GetRunOutputResponse{})
	if output.Output != "Cloning owner/repo...\n" || output.NextCursor != 2 || len(output.Steps) != 1 || output.Steps[0].Name != "work" {
		t.Fatalf("get_run_output = %v", output)
	}

	// A call that does not parse is refused before it reaches the procedure.
	if text := mcpFailure(t, f.mcpTool(t, run, "cancel_job", map[string]any{"job_id": jobID, "reason": "because"})); !strings.Contains(text, "invalid arguments") {
		t.Fatalf("unknown argument: %s", text)
	}
	if text := mcpFailure(t, f.mcpTool(t, run, "list_jobs", map[string]any{"limit": "many"})); !strings.Contains(text, "invalid arguments") {
		t.Fatalf("wrong type: %s", text)
	}

	// An error of the procedure comes back as its Connect code and message.
	if text := mcpFailure(t, f.mcpTool(t, read, "get_job", map[string]any{"job_id": "j_missing"})); text != `not_found: job "j_missing" not found` {
		t.Fatalf("missing job: %s", text)
	}

	// The access of the procedure holds: a read token cannot change a job.
	if text := mcpFailure(t, f.mcpTool(t, read, "cancel_job", map[string]any{"job_id": jobID})); !strings.HasPrefix(text, "permission_denied: ") {
		t.Fatalf("read token cancel_job: %s", text)
	}
	if still, err := f.store.Job(t.Context(), jobID); err != nil || still.State == "cancelled" {
		t.Fatalf("job after a refused cancel = %+v, err = %v", still, err)
	}

	// cancel_job ends a job, a second cancel is refused, and rerun_job starts it again.
	cancelled := mcpOutput(t, f.mcpTool(t, run, "cancel_job", map[string]any{"job_id": jobID}), &jidokav1.CancelJobResponse{})
	if cancelled.Job.State != jidokav1.JobState_JOB_STATE_CANCELLED {
		t.Fatalf("cancelled = %v", cancelled)
	}
	if text := mcpFailure(t, f.mcpTool(t, run, "cancel_job", map[string]any{"job_id": jobID})); !strings.HasPrefix(text, "failed_precondition: ") {
		t.Fatalf("second cancel: %s", text)
	}
	ended := mcpOutput(t, f.mcpTool(t, run, "create_job", map[string]any{"key": "ended", "repository": "owner/repo", "prompt": "End me"}), &jidokav1.CreateJobResponse{})
	mcpOutput(t, f.mcpTool(t, run, "cancel_job", map[string]any{"job_id": ended.Job.Id}), &jidokav1.CancelJobResponse{})
	rerun := mcpOutput(t, f.mcpTool(t, run, "rerun_job", map[string]any{"job_id": ended.Job.Id}), &jidokav1.RerunJobResponse{})
	if rerun.Job.Id != ended.Job.Id || rerun.Job.State != jidokav1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("rerun = %v", rerun)
	}
	replied := mcpOutput(t, f.mcpTool(t, run, "reply_job", map[string]any{"job_id": ended.Job.Id, "message": "Keep it short."}), &jidokav1.ReplyJobResponse{})
	if replied.Job.Id != ended.Job.Id || replied.Job.State != jidokav1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("reply = %v", replied)
	}

	// Automations and stats.
	if _, err := f.createAutomation(t, "nightly", automationSpec("Update dependencies")); err != nil {
		t.Fatal(err)
	}
	if automations := mcpOutput(t, f.mcpTool(t, read, "list_automations", nil), &jidokav1.ListAutomationsResponse{}); len(automations.Automations) != 1 || automations.Automations[0].Name != "nightly" {
		t.Fatalf("list_automations = %v", automations)
	}
	started := mcpOutput(t, f.mcpTool(t, run, "run_automation", map[string]any{"name": "nightly"}), &jidokav1.RunAutomationResponse{})
	if !started.Created || started.Job.CreatedBy != "grokbot" {
		t.Fatalf("run_automation = %v", started)
	}
	if stats := mcpOutput(t, f.mcpTool(t, read, "get_stats", map[string]any{"days": 7}), &jidokav1.GetStatsResponse{}); stats.Days != 7 {
		t.Fatalf("get_stats = %v", stats)
	}

	// What the tools changed is in the audit log, under the token that did it.
	records := parseAuditRecords(t, audit.String())
	for action, target := range map[string]string{"job.started": jobID, "job.cancelled": jobID, "job.rerun": ended.Job.Id} {
		if !hasAudit(records, action, target, "grokbot") {
			t.Errorf("no %s audit record for %s by grokbot in %s", action, target, audit.String())
		}
	}
}

// approve_gate and deny_gate decide a job waiting at a gate, as the token that
// called them.
func TestMCPToolsDecideGates(t *testing.T) {
	f := newFixture(t)
	loaded := gatedFactory()
	f.server.factory = loaded
	f.server.engine.Factory = loaded
	run := f.newScopedToken(t, "mcp-operator", identity.ScopeRun)

	plain := f.run(t, "mcp-plain")
	approving := pauseJobAtGate(t, f, "mcp-gate-1", "# Spec 1")
	denying := pauseJobAtGate(t, f, "mcp-gate-2", "# Spec 2")

	for _, tool := range []string{"approve_gate", "deny_gate"} {
		if text := mcpFailure(t, f.mcpTool(t, run, tool, map[string]any{"job_id": plain.Id})); !strings.HasPrefix(text, "failed_precondition: ") {
			t.Errorf("%s on a job that is not waiting: %s", tool, text)
		}
	}

	approved := mcpOutput(t, f.mcpTool(t, run, "approve_gate", map[string]any{"job_id": approving.ID, "reason": "  looks solid  "}), &jidokav1.ApproveGateResponse{})
	if approved.Job.State != jidokav1.JobState_JOB_STATE_QUEUED || approved.Job.Gate.Decision != jidokav1.GateDecision_GATE_DECISION_APPROVED || approved.Job.Gate.DecidedBy != "mcp-operator" || approved.Job.Gate.Reason != "looks solid" {
		t.Fatalf("approved = %v", approved)
	}
	denied := mcpOutput(t, f.mcpTool(t, run, "deny_gate", map[string]any{"job_id": denying.ID}), &jidokav1.DenyGateResponse{})
	if denied.Job.State != jidokav1.JobState_JOB_STATE_CANCELLED || denied.Job.Gate.Decision != jidokav1.GateDecision_GATE_DECISION_DENIED || denied.Job.Gate.DecidedBy != "mcp-operator" {
		t.Fatalf("denied = %v", denied)
	}
}
