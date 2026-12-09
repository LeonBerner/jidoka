package e2e

import (
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	collectorpb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/traces"
)

// What a trace must never carry: each is text a person, a pipeline or an agent supplied.
const (
	secretPrompt = "PROMPT-SECRET-8f3a"
	secretInput  = "INPUT-SECRET-41c2"
	secretOutput = "AGENT-OUTPUT-77d1"
	secretTool   = "TOOL-INPUT-5e90"
	testModel    = "claude-trace-model"
)

// collector is an OTLP/HTTP receiver that keeps every span it is sent.
type collector struct {
	*httptest.Server
	mu        sync.Mutex
	spans     []*tracepb.Span
	resources []*commonpb.KeyValue
	paths     []string
}

func newCollector(t *testing.T) *collector {
	t.Helper()
	c := &collector{}
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var request collectorpb.ExportTraceServiceRequest
		if err := proto.Unmarshal(body, &request); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.paths = append(c.paths, r.URL.Path)
		for _, resource := range request.ResourceSpans {
			c.resources = append(c.resources, resource.GetResource().GetAttributes()...)
			for _, scope := range resource.ScopeSpans {
				c.spans = append(c.spans, scope.Spans...)
			}
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	t.Cleanup(c.Close)
	return c
}

func (c *collector) received() []*tracepb.Span {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]*tracepb.Span(nil), c.spans...)
}

// named is the spans with a name, newest last.
func named(spans []*tracepb.Span, name string) []*tracepb.Span {
	var found []*tracepb.Span
	for _, span := range spans {
		if span.Name == name {
			found = append(found, span)
		}
	}
	return found
}

// attrs reads a span's attributes as strings and numbers.
func attrs(span *tracepb.Span) map[string]any {
	found := map[string]any{}
	for _, kv := range span.Attributes {
		switch v := kv.Value.Value.(type) {
		case *commonpb.AnyValue_StringValue:
			found[kv.Key] = v.StringValue
		case *commonpb.AnyValue_IntValue:
			found[kv.Key] = v.IntValue
		case *commonpb.AnyValue_BoolValue:
			found[kv.Key] = v.BoolValue
		}
	}
	return found
}

// tracedPipeline extends the default pipeline with an input, so a job can carry a value that a
// trace must not.
func tracedPipeline(t *testing.T, directory string) {
	t.Helper()
	writeFile(t, directory+"/pipelines/traced.yaml", `description: The default steps, with one input.
extends: default
inputs:
  issue:
    description: A value a trace must never carry
    default: ""
`, 0o600)
}

// tracingClaude is the fake claude, with output and tool input that a trace must never carry.
func tracingClaude(output string) string {
	script := claudeScript(output)
	plain := `echo '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"git commit"}}]}}'`
	chatty := `echo '{"type":"assistant","message":{"content":[{"type":"text","text":"` + secretOutput + `"},{"type":"tool_use","name":"Bash","input":{"command":"echo ` + secretTool + `"}}]}}'`
	if !strings.Contains(script, plain) {
		panic("the fake claude no longer prints the line this test replaces")
	}
	return strings.Replace(script, plain, chatty, 1)
}

func TestAJobFromIntakeToMergeIsOneTraceThatCarriesNoText(t *testing.T) {
	receiver := newCollector(t)
	s := startWith(t, options{
		claude:  tracingClaude,
		factory: tracedPipeline,
		config:  "\ntelemetry:\n  otlp_endpoint: " + receiver.URL + "\n",
	})
	created := s.createJob(t, &jidokav1.CreateJobRequest{
		Key: "api:trace-1", Repository: "owner/repo", Pipeline: "traced", Model: testModel,
		Inputs: map[string]string{"issue": secretInput},
		Work:   &jidokav1.CreateJobRequest_Prompt{Prompt: "Add a thing\n\n" + secretPrompt},
	})
	finished := s.waitForState(t, created.Id, jobs.Done)
	trace, err := traces.ParseTraceID(finished.TraceID)
	if err != nil {
		t.Fatalf("the job's trace ID %q: %v", finished.TraceID, err)
	}
	eventually(t, "the job's span", func() bool { return len(named(receiver.received(), "job")) > 0 })
	history, err := s.runs.ForJob(t.Context(), created.Id)
	if err != nil || len(history) != 2 {
		t.Fatalf("runs = %+v, err = %v; want the run that opened the pull request and its merge gate run", history, err)
	}
	runID, judgeID := history[0].ID, history[1].ID
	eventually(t, "both runs' spans", func() bool { return len(named(receiver.received(), "run")) == 2 })
	spans := receiver.received()

	t.Run("it is one trace, with one root", func(t *testing.T) {
		for _, span := range spans {
			if hex.EncodeToString(span.TraceId) != trace.String() {
				t.Errorf("span %q is in trace %x, want the job's %s", span.Name, span.TraceId, trace)
			}
		}
		roots := 0
		for _, span := range spans {
			if len(span.ParentSpanId) == 0 {
				roots++
				if span.Name != "job" {
					t.Errorf("span %q is a root", span.Name)
				}
			}
		}
		if got := len(named(spans, "job")); got != 1 || roots != 1 {
			t.Errorf("%d job spans and %d roots, want one of each", got, roots)
		}
		for _, path := range receiver.paths {
			if path != "/v1/traces" {
				t.Errorf("spans were posted to %q", path)
			}
		}
	})

	byID := map[string]*tracepb.Span{}
	for _, span := range spans {
		byID[hex.EncodeToString(span.SpanId)] = span
	}
	parent := func(span *tracepb.Span) *tracepb.Span { return byID[hex.EncodeToString(span.ParentSpanId)] }

	t.Run("a run holds its steps and a step its agent", func(t *testing.T) {
		job := named(spans, "job")[0]
		runs := map[string]*tracepb.Span{}
		for _, run := range named(spans, "run") {
			if parent(run) != job {
				t.Errorf("run %v is not under the job", attrs(run))
			}
			runs[fmt.Sprint(attrs(run)["jidoka.run.id"])] = run
		}
		run, judge := runs[runID], runs[judgeID]
		if run == nil || judge == nil || attrs(job)["jidoka.job.id"] != created.Id || attrs(job)["jidoka.job.state"] != "done" {
			t.Fatalf("job = %v, runs = %v", attrs(job), runs)
		}
		for _, name := range []string{"step implement", "step publish"} {
			steps := named(spans, name)
			if len(steps) != 1 || parent(steps[0]) != run {
				t.Errorf("%q: %d spans, want one under the first run", name, len(steps))
			}
		}
		for _, name := range []string{"step merge-gate", "step merge"} {
			steps := named(spans, name)
			if len(steps) != 1 || parent(steps[0]) != judge {
				t.Errorf("%q: %d spans, want one under the merge gate run", name, len(steps))
			}
		}
		if checkouts := named(spans, "step checkout"); len(checkouts) != 2 {
			t.Errorf("%d checkout spans, want one in each run", len(checkouts))
		}
		steps := named(spans, "step implement")
		if len(steps) != 1 {
			t.Fatalf("%d step implement spans, want 1: a step has a span only when its runner reports when it started", len(steps))
		}
		implement := steps[0]
		if got, want := hex.EncodeToString(implement.SpanId), trace.StepSpan(runID, 1).String(); got != want {
			t.Errorf("the implement step's span is %s, want %s, the one its traceparent names", got, want)
		}
		agents := named(spans, "invoke_agent implement")
		if len(agents) != 1 || parent(agents[0]) != implement {
			t.Fatalf("invoke_agent spans = %d, want one under the implement step", len(agents))
		}
		got := attrs(agents[0])
		if got["gen_ai.operation.name"] != "invoke_agent" || got["gen_ai.agent.name"] != "implement" || got["gen_ai.provider.name"] != "anthropic" || got["gen_ai.request.model"] != testModel {
			t.Errorf("agent attributes = %v", got)
		}
	})

	// These need the runner to report what each agent did, which `jidoka agent` records in
	// usage.json (the runner side of ADR 0011).
	t.Run("the agent carries its tokens and tool calls", func(t *testing.T) {
		agents := named(spans, "invoke_agent implement")
		if len(agents) != 1 {
			t.Fatalf("invoke_agent spans = %d", len(agents))
		}
		got := attrs(agents[0])
		if got["gen_ai.usage.input_tokens"] != int64(100) || got["gen_ai.usage.output_tokens"] != int64(20) {
			t.Errorf("tokens = %v in, %v out, want 100 and 20", got["gen_ai.usage.input_tokens"], got["gen_ai.usage.output_tokens"])
		}
		tools := named(spans, "execute_tool Bash")
		if len(tools) != 1 || parent(tools[0]) != agents[0] || attrs(tools[0])["gen_ai.tool.name"] != "Bash" {
			t.Errorf("execute_tool Bash spans = %d, want one under the agent", len(tools))
		}
	})

	// The control plane puts the traceparent on each step of the run request, and the runner
	// sets it as TRACEPARENT. The span it names is the step's span in the trace above.
	t.Run("a step's environment names its span", func(t *testing.T) {
		want := "TRACEPARENT=" + traces.TraceParent(trace, trace.StepSpan(runID, 1))
		if environment := s.read(t, "env"); !strings.Contains(environment, want) {
			t.Errorf("the implement step's environment has no %q", want)
		}
	})

	t.Run("no span says what a person, a pipeline or an agent wrote", func(t *testing.T) {
		forbidden := []string{secretPrompt, secretInput, secretOutput, secretTool, "fixture-anthropic", "fixture-github", "must-not-leak", "THE REQUEST"}
		var texts []string
		for _, kv := range receiver.resources {
			texts = append(texts, kv.Key, kv.GetValue().GetStringValue())
		}
		for _, span := range spans {
			texts = append(texts, span.Name, span.GetStatus().GetMessage())
			for _, kv := range span.Attributes {
				texts = append(texts, kv.Key, fmt.Sprint(attrs(span)[kv.Key]))
			}
		}
		for _, text := range texts {
			for _, secret := range forbidden {
				if strings.Contains(text, secret) {
					t.Errorf("a span carries %q in %q", secret, text)
				}
			}
		}
	})

	t.Run("the resource names the service", func(t *testing.T) {
		resource := map[string]string{}
		for _, kv := range receiver.resources {
			resource[kv.Key] = kv.GetValue().GetStringValue()
		}
		if resource["service.name"] != "jidoka" || resource["service.version"] != "test" {
			t.Errorf("resource = %v", resource)
		}
	})
}

func TestAJobMadeWithoutTelemetrySendsNoSpans(t *testing.T) {
	receiver := newCollector(t)
	s := start(t)
	created := s.createPromptJob(t, "api:untraced", "default", "Add a thing\n\nTHE REQUEST")
	finished := s.waitForState(t, created.Id, jobs.Done)
	if finished.TraceID != "" {
		t.Errorf("a job made with telemetry off has trace ID %q", finished.TraceID)
	}
	if got := len(receiver.received()); got != 0 {
		t.Errorf("%d spans reached a collector nobody configured", got)
	}
	if environment := s.read(t, "env"); strings.Contains(environment, "TRACEPARENT=") {
		t.Error("an untraced job's step has a TRACEPARENT")
	}
}
