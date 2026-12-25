package controlplane_test

import (
	"encoding/json"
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
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/identity"
)

type toolResult struct {
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

func rpc(method string, params any) map[string]any {
	call := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
	if params != nil {
		call["params"] = params
	}
	return call
}

func callTool(t *testing.T, by *planetest.Client, name string, args map[string]any) toolResult {
	t.Helper()
	answer := by.Post(t, "/mcp", rpc("tools/call", map[string]any{"name": name, "arguments": args}))
	var reply struct {
		Error  json.RawMessage `json:"error"`
		Result toolResult      `json:"result"`
	}
	if err := json.Unmarshal([]byte(answer.Body), &reply); err != nil || answer.Status != http.StatusOK || reply.Error != nil || len(reply.Result.Content) == 0 {
		t.Fatalf("%s = %d: %s, err = %v", name, answer.Status, answer.Body, err)
	}
	return reply.Result
}

func mcpOutput[M proto.Message](t *testing.T, result toolResult, message M) M {
	t.Helper()
	if result.IsError {
		t.Fatalf("tool error: %s", result.Content[0].Text)
	}
	if err := protojson.Unmarshal([]byte(result.Content[0].Text), message); err != nil {
		t.Fatalf("result is not a %T: %v: %s", message, err, result.Content[0].Text)
	}
	return message
}

func mcpFailure(t *testing.T, result toolResult) string {
	t.Helper()
	if !result.IsError {
		t.Fatalf("tool call succeeded, want an error: %s", result.Content[0].Text)
	}
	return result.Content[0].Text
}

func TestMCPHandshakeAndProtocol(t *testing.T) {
	grokbot := planetest.Start(t, planetest.Options{}).HostToken(t, "grokbot", identity.ScopeRun)

	answer := grokbot.Post(t, "/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      "init-1",
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "grokbot", "version": "1.0"},
		},
	})
	if answer.Status != http.StatusOK {
		t.Fatalf("initialize status = %d: %s", answer.Status, answer.Body)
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
	if err := json.Unmarshal([]byte(answer.Body), &initResp); err != nil {
		t.Fatalf("%v: %s", err, answer.Body)
	}
	if initResp.ID != "init-1" || initResp.Result.ProtocolVersion != "2025-03-26" || initResp.Result.ServerInfo.Name != "jidoka" || initResp.Result.ServerInfo.Version != "v1.2.3" || initResp.Result.Capabilities.Tools == nil {
		t.Fatalf("init = %+v", initResp)
	}

	answer = grokbot.Post(t, "/mcp", map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	if answer.Status != http.StatusAccepted || len(strings.TrimSpace(answer.Body)) != 0 {
		t.Fatalf("notification status = %d, body = %q", answer.Status, answer.Body)
	}

	answer = grokbot.Post(t, "/mcp", map[string]any{"jsonrpc": "2.0", "id": 2, "method": "ping"})
	if answer.Status != http.StatusOK || !strings.Contains(answer.Body, `"result":{}`) {
		t.Fatalf("ping = %d: %s", answer.Status, answer.Body)
	}

	answer = grokbot.Post(t, "/mcp", map[string]any{"jsonrpc": "2.0", "id": 4, "method": "nope/method"})
	if answer.Status != http.StatusOK || !strings.Contains(answer.Body, `"code":-32601`) {
		t.Fatalf("unknown method = %d: %s", answer.Status, answer.Body)
	}
	answer = grokbot.Post(t, "/mcp", map[string]any{"jsonrpc": "2.0", "id": 5, "method": "tools/call", "params": map[string]any{"name": "delete_everything"}})
	if answer.Status != http.StatusOK || !strings.Contains(answer.Body, `"code":-32602`) {
		t.Fatalf("unknown tool = %d: %s", answer.Status, answer.Body)
	}

	answer = grokbot.Post(t, "/mcp", []map[string]any{
		{"jsonrpc": "2.0", "id": 10, "method": "ping"},
		{"jsonrpc": "2.0", "method": "notifications/initialized"},
		{"jsonrpc": "2.0", "id": 11, "method": "tools/list"},
	})
	var replies []json.RawMessage
	if err := json.Unmarshal([]byte(answer.Body), &replies); err != nil || answer.Status != http.StatusOK || len(replies) != 2 {
		t.Fatalf("batch = %d: %s, err = %v", answer.Status, answer.Body, err)
	}

	if got := grokbot.Get(t, "/mcp"); got.Status != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp status = %d, want 405", got.Status)
	}
}

func TestMCPRefusesCallersWithoutAUsableBearerToken(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	revoked := p.HostToken(t, "grokbot", identity.ScopeRun)
	if err := p.Stores.Identity.RevokeToken(t.Context(), "grokbot"); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		by   *planetest.Client
		want int
	}{
		"no token":      {p.Anyone(), http.StatusUnauthorized},
		"unknown token": {p.WithToken("jd_nope"), http.StatusUnauthorized},
		"revoked token": {revoked, http.StatusUnauthorized},
		"runner token":  {p.WithToken(p.NewRunner(t, "vm-runner").Token), http.StatusForbidden},
		"a session":     {p.SignIn(t, p.Operator.Token), http.StatusUnauthorized},
	} {
		if answer := test.by.Post(t, "/mcp", rpc("tools/list", nil)); answer.Status != test.want {
			t.Errorf("%s: status = %d, want %d: %s", name, answer.Status, test.want, answer.Body)
		}
	}
}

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

	body := planetest.Start(t, planetest.Options{}).HostToken(t, "watcher", identity.ScopeRead).Post(t, "/mcp", rpc("tools/list", nil)).Body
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
	if err := json.Unmarshal([]byte(body), &reply); err != nil {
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

func TestMCPToolsRunTheConnectProcedures(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	run := p.HostToken(t, "grokbot", identity.ScopeRun)
	read := p.HostToken(t, "watcher", identity.ScopeRead)

	arguments := map[string]any{"key": "slack:C1:100", "repository": "owner/repo", "prompt": "Add MCP support\n\nInclude scope checks."}
	created := mcpOutput(t, callTool(t, run, "create_job", arguments), &jidokav1.CreateJobResponse{})
	if !created.Created || created.Job.Source != "mcp" || created.Job.CreatedBy != "grokbot" || created.Job.State != jidokav1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("created = %v", created)
	}
	jobID := created.Job.Id
	if again := mcpOutput(t, callTool(t, run, "create_job", arguments), &jidokav1.CreateJobResponse{}); again.Created || again.Job.Id != jobID {
		t.Fatalf("repeated = %v", again)
	}
	direct := planetest.Must(t, run.Jobs.CreateJob, planetest.NewJob("direct")).Job
	if direct.Source != "api" {
		t.Fatalf("direct = %v, want a job from the API", direct)
	}

	got := mcpOutput(t, callTool(t, read, "get_job", map[string]any{"job_id": jobID}), &jidokav1.GetJobResponse{})
	if got.Job.Id != jobID || got.Job.Repository != "owner/repo" {
		t.Fatalf("get_job = %v", got)
	}
	if text := callTool(t, read, "get_job", map[string]any{"job_id": jobID}).Content[0].Text; !strings.HasPrefix(text, `{"job":{"id":"`+jobID+`","title"`) {
		t.Fatalf("get_job text = %s", text)
	}
	listed := mcpOutput(t, callTool(t, read, "list_jobs", map[string]any{"source": "mcp", "states": []string{"JOB_STATE_QUEUED"}}), &jidokav1.ListJobsResponse{})
	if len(listed.Jobs) != 1 || listed.Jobs[0].Id != jobID {
		t.Fatalf("list_jobs = %v", listed)
	}

	planetest.Must(t, run.Jobs.CancelJob, &jidokav1.CancelJobRequest{JobId: direct.Id})
	runner := p.NewRunner(t, "runner-1")
	runRequest := runner.Next(t)
	if runRequest.JobID != jobID {
		t.Fatalf("given run %+v for job %s", runRequest, jobID)
	}
	sendEvents(t, runner, runRequest.RunID, stepEvent(1, "work"), outputEvent(2, "stdout", "Cloning owner/repo...\n"))
	withRun := mcpOutput(t, callTool(t, read, "get_job", map[string]any{"job_id": jobID}), &jidokav1.GetJobResponse{})
	if len(withRun.Runs) != 1 || withRun.Runs[0].Id != runRequest.RunID {
		t.Fatalf("runs = %v", withRun.Runs)
	}
	output := mcpOutput(t, callTool(t, read, "get_run_output", map[string]any{"run_id": withRun.Runs[0].Id}), &jidokav1.GetRunOutputResponse{})
	if output.Output != "Cloning owner/repo...\n" || output.NextCursor != 2 || len(output.Steps) != 1 || output.Steps[0].Name != "work" {
		t.Fatalf("get_run_output = %v", output)
	}

	if text := mcpFailure(t, callTool(t, run, "cancel_job", map[string]any{"job_id": jobID, "reason": "because"})); !strings.Contains(text, "invalid arguments") {
		t.Fatalf("unknown argument: %s", text)
	}
	if text := mcpFailure(t, callTool(t, run, "list_jobs", map[string]any{"limit": "many"})); !strings.Contains(text, "invalid arguments") {
		t.Fatalf("wrong type: %s", text)
	}

	if text := mcpFailure(t, callTool(t, read, "get_job", map[string]any{"job_id": "j_missing"})); text != `not_found: job "j_missing" not found` {
		t.Fatalf("missing job: %s", text)
	}

	if text := mcpFailure(t, callTool(t, read, "cancel_job", map[string]any{"job_id": jobID})); !strings.HasPrefix(text, "permission_denied: ") {
		t.Fatalf("read token cancel_job: %s", text)
	}
	if still := p.Job(t, jobID).Job.State; still != jidokav1.JobState_JOB_STATE_RUNNING {
		t.Fatalf("job after a refused cancel = %s", still)
	}

	cancelled := mcpOutput(t, callTool(t, run, "cancel_job", map[string]any{"job_id": jobID}), &jidokav1.CancelJobResponse{})
	if cancelled.Job.State != jidokav1.JobState_JOB_STATE_CANCELLED {
		t.Fatalf("cancelled = %v", cancelled)
	}
	if text := mcpFailure(t, callTool(t, run, "cancel_job", map[string]any{"job_id": jobID})); !strings.HasPrefix(text, "failed_precondition: ") {
		t.Fatalf("second cancel: %s", text)
	}
	ended := mcpOutput(t, callTool(t, run, "create_job", map[string]any{"key": "ended", "repository": "owner/repo", "prompt": "End me"}), &jidokav1.CreateJobResponse{})
	mcpOutput(t, callTool(t, run, "cancel_job", map[string]any{"job_id": ended.Job.Id}), &jidokav1.CancelJobResponse{})
	rerun := mcpOutput(t, callTool(t, run, "rerun_job", map[string]any{"job_id": ended.Job.Id}), &jidokav1.RerunJobResponse{})
	if rerun.Job.Id != ended.Job.Id || rerun.Job.State != jidokav1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("rerun = %v", rerun)
	}
	replied := mcpOutput(t, callTool(t, run, "reply_job", map[string]any{"job_id": ended.Job.Id, "message": "Keep it short."}), &jidokav1.ReplyJobResponse{})
	if replied.Job.Id != ended.Job.Id || replied.Job.State != jidokav1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("reply = %v", replied)
	}

	planetest.Must(t, p.Operator.Automations.CreateAutomation, &jidokav1.CreateAutomationRequest{
		Name: "nightly", Spec: &jidokav1.AutomationSpec{Repository: planetest.Repository, Pipeline: "default", Prompt: "Update dependencies"},
	})
	if automations := mcpOutput(t, callTool(t, read, "list_automations", nil), &jidokav1.ListAutomationsResponse{}); len(automations.Automations) != 1 || automations.Automations[0].Name != "nightly" {
		t.Fatalf("list_automations = %v", automations)
	}
	started := mcpOutput(t, callTool(t, run, "run_automation", map[string]any{"name": "nightly"}), &jidokav1.RunAutomationResponse{})
	if !started.Created || started.Job.CreatedBy != "grokbot" {
		t.Fatalf("run_automation = %v", started)
	}
	if stats := mcpOutput(t, callTool(t, read, "get_stats", map[string]any{"days": 7}), &jidokav1.GetStatsResponse{}); stats.Days != 7 {
		t.Fatalf("get_stats = %v", stats)
	}

	for action, target := range map[string]string{"job.started": jobID, "job.cancelled": jobID, "job.rerun": ended.Job.Id} {
		if !audited(p, action, target, "grokbot") {
			t.Errorf("no %s audit record for %s by grokbot in %+v", action, target, p.Log.Audit(action))
		}
	}
}

func TestMCPToolsDecideGates(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(gated())})
	run := p.HostToken(t, "mcp-operator", identity.ScopeRun)
	runner := p.NewRunner(t, "runner-1")
	approving := waitsAtTheSpec(t, p, runner, planetest.NewJob("mcp-gate-1"), "# Spec 1")
	denying := waitsAtTheSpec(t, p, runner, planetest.NewJob("mcp-gate-2"), "# Spec 2")
	returning := waitsAtTheSpec(t, p, runner, planetest.NewJob("mcp-gate-3"), "# Spec 3")
	plain := p.StartJob(t, planetest.NewJob("mcp-plain"))
	for _, tool := range []string{"approve_gate", "deny_gate"} {
		if text := mcpFailure(t, callTool(t, run, tool, map[string]any{"job_id": plain.Id})); !strings.HasPrefix(text, "failed_precondition: ") {
			t.Errorf("%s on a job that is not waiting: %s", tool, text)
		}
	}

	approved := mcpOutput(t, callTool(t, run, "approve_gate", map[string]any{"job_id": approving, "reason": "  looks solid  "}), &jidokav1.ApproveGateResponse{})
	if approved.Job.State != jidokav1.JobState_JOB_STATE_QUEUED || approved.Job.Gate.Decision != jidokav1.GateDecision_GATE_DECISION_APPROVED || approved.Job.Gate.DecidedBy != "mcp-operator" || approved.Job.Gate.Reason != "looks solid" {
		t.Fatalf("approved = %v", approved)
	}
	denied := mcpOutput(t, callTool(t, run, "deny_gate", map[string]any{"job_id": denying}), &jidokav1.DenyGateResponse{})
	if denied.Job.State != jidokav1.JobState_JOB_STATE_CANCELLED || denied.Job.Gate.Decision != jidokav1.GateDecision_GATE_DECISION_DENIED || denied.Job.Gate.DecidedBy != "mcp-operator" {
		t.Fatalf("denied = %v", denied)
	}
	read := mcpOutput(t, callTool(t, run, "get_gate_change", map[string]any{"job_id": returning}), &jidokav1.GetGateChangeResponse{})
	if read.RunId == "" {
		t.Fatalf("change = %v", read)
	}
	sent := mcpOutput(t, callTool(t, run, "send_back_gate", map[string]any{"job_id": returning, "message": "Name the owner."}), &jidokav1.SendBackGateResponse{})
	if sent.Job.State != jidokav1.JobState_JOB_STATE_QUEUED || sent.Job.Gate.Decision != jidokav1.GateDecision_GATE_DECISION_SENT_BACK || sent.Job.Gate.DecidedBy != "mcp-operator" {
		t.Fatalf("sent back = %v", sent)
	}
}

func TestAnMCPToolTakesTheOptionsOfAnAgentAsOneArgument(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	run := p.HostToken(t, "grokbot", identity.ScopeRun)
	arguments := map[string]any{"key": "options", "repository": "owner/repo", "prompt": "Fix it", "options": map[string]any{"harness": "codex", "effort": "ultra"}}
	if job := mcpOutput(t, callTool(t, run, "create_job", arguments), &jidokav1.CreateJobResponse{}).Job; optionsOf(job) != (gotOptions{harness: "codex", effort: "ultra"}) {
		t.Errorf("the options of the job = %+v", optionsOf(job))
	}
	arguments = map[string]any{"key": "flat", "repository": "owner/repo", "prompt": "Fix it", "harness": "codex"}
	if failure := mcpFailure(t, callTool(t, run, "create_job", arguments)); !strings.Contains(failure, `unknown field "harness"`) {
		t.Errorf("a harness outside the options: %s", failure)
	}
}
