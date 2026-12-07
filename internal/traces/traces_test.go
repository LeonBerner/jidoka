package traces

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

var (
	trace = TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	t0    = time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
)

func ptr[T any](v T) *T { return &v }

// secrets are text that a run holds and a span must never carry.
const (
	secretPrompt = "PROMPT-fix-the-login-bug"
	secretOutput = "OUTPUT-the-agent-said-this"
	secretError  = "ERROR-token-ghp_abcdef"
	secretInput  = "INPUT-tool-argument"
)

func runFacts() RunFacts {
	return RunFacts{
		ID: "r_1", State: "succeeded", Started: t0, Ended: t0.Add(10 * time.Minute),
		Stages: []runnerv1.StageResult{
			{Name: "checkout", Kind: "shell", State: "skipped"},
			{Name: "implement", Kind: "agent", State: "failed", Outcome: secretOutput, Error: secretError,
				StartedAt: t0.Add(time.Minute), DurationMillis: 5 * 60_000, Agents: []runnerv1.Agent{{
					Name: "coder", Harness: "claude", Model: "sonnet",
					StartedAt: t0.Add(2 * time.Minute), EndedAt: t0.Add(5 * time.Minute),
					InputTokens: ptr(int64(1200)), OutputTokens: ptr(int64(300)),
					Tools: []runnerv1.ToolCall{
						{Name: "Bash", StartedAt: t0.Add(3 * time.Minute), EndedAt: t0.Add(4 * time.Minute)},
						{Name: "Edit", StartedAt: t0.Add(4 * time.Minute), Failed: true},
					},
					ToolsDropped: 3,
				}}},
			{Name: "test", Kind: "shell", State: "succeeded", StartedAt: t0.Add(6 * time.Minute), DurationMillis: 60_000},
		},
	}
}

func byName(t *testing.T, spans []Span) map[string]Span {
	t.Helper()
	found := map[string]Span{}
	for _, span := range spans {
		if _, dup := found[span.Name]; dup {
			t.Fatalf("two spans named %q", span.Name)
		}
		found[span.Name] = span
	}
	return found
}

func attrs(span Span) map[string]any {
	found := map[string]any{}
	for _, attr := range span.Attrs {
		found[attr.Key] = attr.Value()
	}
	return found
}

func TestSpanIDsAreDerivedFromTheTraceAndThePath(t *testing.T) {
	// The ADR fixes the derivation, so a retried export and a step's traceparent agree.
	sum := sha256.Sum256(append(trace[:], "run/r_1"...))
	if got := trace.SpanID("run", "r_1"); got != SpanID(sum[:8]) {
		t.Errorf("SpanID = %s, want the first 8 bytes of SHA-256 over the trace ID and run/r_1", got)
	}
	other := TraceID{9}
	ids := map[SpanID]string{}
	for name, id := range map[string]SpanID{
		"job": trace.SpanID("job"), "run": trace.SpanID("run", "r_1"), "other run": trace.SpanID("run", "r_2"),
		"step": trace.StepSpan("r_1", 0), "next step": trace.StepSpan("r_1", 1), "other trace": other.SpanID("job"),
	} {
		if prior, dup := ids[id]; dup {
			t.Errorf("%s and %s share span ID %s", name, prior, id)
		}
		ids[id] = name
	}
	if trace.StepSpan("r_1", 2) != trace.SpanID("run", "r_1", "step", "2") {
		t.Error("StepSpan is not the path run/<id>/step/<position>")
	}
}

func TestTraceParentIsAW3CHeader(t *testing.T) {
	got := TraceParent(trace, trace.StepSpan("r_1", 1))
	want := fmt.Sprintf("00-%s-%s-01", "0102030405060708090a0b0c0d0e0f10", trace.StepSpan("r_1", 1))
	if got != want || len(got) != 55 {
		t.Errorf("TraceParent = %q, want %q", got, want)
	}
}

func TestParseTraceIDReadsWhatTheStoreWrites(t *testing.T) {
	id, err := ParseTraceID(trace.String())
	if err != nil || id != trace {
		t.Fatalf("ParseTraceID(%s) = %v, %v", trace, id, err)
	}
	for _, bad := range []string{"", "abc", strings.Repeat("z", 32), strings.Repeat("0", 32)} {
		if _, err := ParseTraceID(bad); err == nil {
			t.Errorf("ParseTraceID(%q) succeeded", bad)
		}
	}
}

func TestARunIsParentedToItsJobAndItsStepsToTheRun(t *testing.T) {
	spans := byName(t, RunSpans(trace, runFacts()))
	run := spans["run"]
	if run.Parent != JobSpan(trace, JobFacts{}).ID {
		t.Errorf("the run's parent is %s, want the job's span", run.Parent)
	}
	implement, test := spans["step implement"], spans["step test"]
	if implement.Parent != run.ID || test.Parent != run.ID {
		t.Errorf("steps are not parented to the run: %s, %s", implement.Parent, test.Parent)
	}
	if implement.ID != trace.StepSpan("r_1", 1) || test.ID != trace.StepSpan("r_1", 2) {
		t.Error("a step's span is not the one the control plane sent the runner as its traceparent")
	}
	agent := spans["invoke_agent coder"]
	if agent.Parent != implement.ID {
		t.Errorf("the agent's parent is %s, want its step", agent.Parent)
	}
	for _, name := range []string{"execute_tool Bash", "execute_tool Edit"} {
		if spans[name].Parent != agent.ID {
			t.Errorf("%s is not parented to its agent", name)
		}
	}
	if _, ran := spans["step checkout"]; ran {
		t.Error("a skipped step has a span")
	}
	if len(spans) != 6 {
		t.Errorf("got %d spans, want run, 2 steps, an agent and 2 tools", len(spans))
	}
	for name, span := range spans {
		if span.Trace != trace {
			t.Errorf("%s is in trace %s", name, span.Trace)
		}
	}
}

func TestTimesComeFromTheRunnersEvidence(t *testing.T) {
	spans := byName(t, RunSpans(trace, runFacts()))
	if got := spans["step implement"]; !got.Start.Equal(t0.Add(time.Minute)) || !got.End.Equal(t0.Add(6*time.Minute)) {
		t.Errorf("step runs %s to %s", got.Start, got.End)
	}
	if got := spans["invoke_agent coder"]; !got.Start.Equal(t0.Add(2*time.Minute)) || !got.End.Equal(t0.Add(5*time.Minute)) {
		t.Errorf("agent runs %s to %s", got.Start, got.End)
	}
	// A tool that never returned ends with its agent.
	if got := spans["execute_tool Edit"]; !got.End.Equal(t0.Add(5 * time.Minute)) {
		t.Errorf("a tool with no end time ends at %s, want its agent's end", got.End)
	}
}

func TestAnAgentWithNoTimesTakesItsSteps(t *testing.T) {
	facts := runFacts()
	facts.Stages[1].Agents[0].StartedAt, facts.Stages[1].Agents[0].EndedAt = time.Time{}, time.Time{}
	got := byName(t, RunSpans(trace, facts))["invoke_agent coder"]
	if !got.Start.Equal(t0.Add(time.Minute)) || !got.End.Equal(t0.Add(6*time.Minute)) {
		t.Errorf("agent runs %s to %s, want its step's", got.Start, got.End)
	}
}

func TestAgentAttributesFollowTheGenAIConventions(t *testing.T) {
	spans := byName(t, RunSpans(trace, runFacts()))
	agent := spans["invoke_agent coder"]
	want := map[string]any{
		"gen_ai.operation.name": "invoke_agent", "gen_ai.agent.name": "coder", "gen_ai.provider.name": "anthropic",
		"gen_ai.request.model": "sonnet", "gen_ai.usage.input_tokens": int64(1200), "gen_ai.usage.output_tokens": int64(300),
		"jidoka.agent.harness": "claude", "jidoka.agent.tools_dropped": int64(3),
	}
	if got := attrs(agent); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("agent attributes = %v, want %v", got, want)
	}
	if agent.Kind != Client {
		t.Error("an agent is not a client span")
	}
	tool := attrs(spans["execute_tool Bash"])
	if want := "map[gen_ai.operation.name:execute_tool gen_ai.tool.name:Bash]"; fmt.Sprint(tool) != want {
		t.Errorf("tool attributes = %v, want %s", tool, want)
	}
}

func TestProvidersFollowTheHarness(t *testing.T) {
	for harness, want := range map[string]string{"claude": "anthropic", "codex": "openai", "agy": "gcp.gemini", "pi": "", "other": ""} {
		facts := RunFacts{ID: "r", Stages: []runnerv1.StageResult{{
			Name: "s", State: "succeeded", StartedAt: t0, Agents: []runnerv1.Agent{{Name: "a", Harness: harness}},
		}}}
		got, has := attrs(byName(t, RunSpans(trace, facts))["invoke_agent a"])["gen_ai.provider.name"]
		if has != (want != "") || want != "" && got != want {
			t.Errorf("%s: gen_ai.provider.name = %v (set: %v), want %q", harness, got, has, want)
		}
	}
}

func TestAnAgentWithNoModelOrTokensSetsNone(t *testing.T) {
	facts := RunFacts{ID: "r", Stages: []runnerv1.StageResult{{
		Name: "s", State: "succeeded", StartedAt: t0, Agents: []runnerv1.Agent{{Name: "a", Harness: "pi"}},
	}}}
	got := attrs(byName(t, RunSpans(trace, facts))["invoke_agent a"])
	for _, key := range []string{"gen_ai.request.model", "gen_ai.usage.input_tokens", "gen_ai.usage.output_tokens"} {
		if _, has := got[key]; has {
			t.Errorf("%s is set for an agent that reported nothing", key)
		}
	}
}

func TestAFailedSpanSaysOnlyItsState(t *testing.T) {
	spans := byName(t, RunSpans(trace, runFacts()))
	if got := spans["step implement"].Status; got != (Status{Code: Error, Description: "failed"}) {
		t.Errorf("a failed step has status %+v", got)
	}
	if got := spans["execute_tool Edit"].Status; got != (Status{Code: Error, Description: "failed"}) {
		t.Errorf("a failed tool has status %+v", got)
	}
	if got := spans["step test"].Status; got != (Status{}) {
		t.Errorf("a step that succeeded has status %+v", got)
	}
	timedOut := RunSpans(trace, RunFacts{ID: "r", State: "timed_out", Ended: t0})
	if got := timedOut[0].Status; got != (Status{Code: Error, Description: "timed_out"}) {
		t.Errorf("a timed out run has status %+v", got)
	}
	cancelled := RunSpans(trace, RunFacts{ID: "r", State: "cancelled", Ended: t0})
	if cancelled[0].Status.Code == Error {
		t.Error("a cancelled run is an error")
	}
}

func TestTheJobSpanIsTheRoot(t *testing.T) {
	job := JobSpan(trace, JobFacts{ID: "j_1", Repo: "acme/api", Pipeline: "fix", Origin: "web", State: "failed", Created: t0, Ended: t0.Add(time.Hour)})
	if job.Parent != (SpanID{}) || job.Name != "job" || job.ID != trace.SpanID("job") {
		t.Errorf("job span = %+v", job)
	}
	if job.Status != (Status{Code: Error, Description: "failed"}) {
		t.Errorf("a failed job has status %+v", job.Status)
	}
	want := "map[jidoka.job.id:j_1 jidoka.job.origin:web jidoka.job.pipeline:fix jidoka.job.repo:acme/api jidoka.job.state:failed]"
	if got := fmt.Sprint(attrs(job)); got != want {
		t.Errorf("job attributes = %s, want %s", got, want)
	}
	done := JobSpan(trace, JobFacts{State: "done"})
	if done.Status != (Status{}) {
		t.Errorf("a job that is done has status %+v", done.Status)
	}
}

func TestNoSpanCarriesWhatARunSaysOrDoes(t *testing.T) {
	facts := runFacts()
	facts.Stages[1].Agents[0].Tools[0].Name = "Bash"
	// Every field of the runner's results that holds text a person or a model wrote.
	facts.Stages[1].Error = secretError
	facts.Stages[1].Outcome = secretOutput
	job := JobSpan(trace, JobFacts{ID: "j_1", Repo: "acme/api", Pipeline: "fix", Origin: "web", State: "done", Created: t0, Ended: t0})
	for _, span := range append(RunSpans(trace, facts), job) {
		fields := []string{span.Name, span.Status.Description}
		for _, attr := range span.Attrs {
			fields = append(fields, attr.Key, fmt.Sprint(attr.Value()))
		}
		for _, field := range fields {
			for _, secret := range []string{secretPrompt, secretOutput, secretError, secretInput} {
				if strings.Contains(field, secret) {
					t.Errorf("span %q carries %q in %q", span.Name, secret, field)
				}
			}
		}
	}
}

func TestAtMostMaxToolCallsGetASpan(t *testing.T) {
	tools := make([]runnerv1.ToolCall, runnerv1.MaxToolCalls+5)
	for i := range tools {
		tools[i] = runnerv1.ToolCall{Name: "Read", StartedAt: t0}
	}
	facts := RunFacts{ID: "r", Stages: []runnerv1.StageResult{{
		Name: "s", State: "succeeded", StartedAt: t0, Agents: []runnerv1.Agent{{Name: "a", Harness: "claude", Tools: tools}},
	}}}
	spans := RunSpans(trace, facts)
	ids := map[SpanID]bool{}
	for _, span := range spans {
		if ids[span.ID] {
			t.Fatalf("span ID %s is used twice", span.ID)
		}
		ids[span.ID] = true
	}
	if want := 1 + 1 + 1 + runnerv1.MaxToolCalls; len(spans) != want {
		t.Errorf("got %d spans, want %d", len(spans), want)
	}
	// The runner is untrusted: the calls past the cap count as dropped, on top of the runner's own count.
	for _, span := range spans {
		if span.Name == "invoke_agent a" {
			if got := attrs(span)["jidoka.agent.tools_dropped"]; got != int64(5) {
				t.Errorf("tools_dropped = %v, want the 5 calls past the cap", got)
			}
		}
	}
	facts.Stages[0].Agents[0].ToolsDropped = 3
	for _, span := range RunSpans(trace, facts) {
		if span.Name == "invoke_agent a" {
			if got := attrs(span)["jidoka.agent.tools_dropped"]; got != int64(8) {
				t.Errorf("tools_dropped = %v, want the runner's 3 and the 5 past the cap", got)
			}
		}
	}
}

func TestNamesTheRunnerReportsAreClipped(t *testing.T) {
	long := strings.Repeat("é", 200) + "ghp_secret"
	facts := RunFacts{ID: "r", Stages: []runnerv1.StageResult{{
		Name: long, Kind: long, State: "succeeded", StartedAt: t0,
		Agents: []runnerv1.Agent{{Name: long, Harness: long, Model: long, Tools: []runnerv1.ToolCall{{Name: long, StartedAt: t0}}}},
	}}}
	for _, span := range RunSpans(trace, facts) {
		fields := []string{span.Name}
		for _, attr := range span.Attrs {
			if text, ok := attr.Value().(string); ok {
				fields = append(fields, text)
			}
		}
		for _, field := range fields {
			if strings.Contains(field, "ghp_secret") || !utf8.ValidString(field) {
				t.Errorf("span %q has an unclipped or broken value %q", span.Name, field)
			}
			// "invoke_agent " and "execute_tool " are the longest prefixes.
			if len(field) > maxNameBytes+len("invoke_agent ") {
				t.Errorf("span %q has a %d byte value", span.Name, len(field))
			}
		}
	}
}

func TestTwoAgentsOfOneStepHaveTheirOwnSpans(t *testing.T) {
	facts := RunFacts{ID: "r", Stages: []runnerv1.StageResult{{
		Name: "s", State: "succeeded", StartedAt: t0,
		Agents: []runnerv1.Agent{{Name: "plan", Harness: "claude"}, {Name: "build", Harness: "codex"}},
	}}}
	spans := byName(t, RunSpans(trace, facts))
	if spans["invoke_agent plan"].ID == spans["invoke_agent build"].ID {
		t.Error("two agents share a span ID")
	}
}

func TestTheSameFactsGiveTheSameSpans(t *testing.T) {
	first, second := RunSpans(trace, runFacts()), RunSpans(trace, runFacts())
	if fmt.Sprint(first) != fmt.Sprint(second) {
		t.Error("two builds of the same facts differ")
	}
}

// A runner can report any number of steps and agents, so a run's trace has a bound.
func TestAtMostMaxStagesAndMaxAgentsGetSpans(t *testing.T) {
	agents := make([]runnerv1.Agent, maxAgentsPerStage+5)
	for i := range agents {
		agents[i] = runnerv1.Agent{Name: "a", Harness: "claude"}
	}
	stages := make([]runnerv1.StageResult, maxStages+5)
	for i := range stages {
		stages[i] = runnerv1.StageResult{Name: "s", State: "succeeded", StartedAt: t0}
	}
	stages[0].Agents = agents
	spans := RunSpans(trace, RunFacts{ID: "r", Stages: stages})
	if want := 1 + maxStages + maxAgentsPerStage; len(spans) != want {
		t.Errorf("got %d spans, want %d: the run, %d steps and %d agents", len(spans), want, maxStages, maxAgentsPerStage)
	}
}

// A tool name is text a model wrote: it is kept only when it looks like a name.
func TestAToolNameThatIsNotANameIsReportedAsOther(t *testing.T) {
	names := map[string]string{
		"Bash": "Bash", "mcp__server__tool": "mcp__server__tool", "ns:tool/v1.2-x": "ns:tool/v1.2-x",
		"": "other", "rm -rf ~ token=ghp_abc": "other", "line\nbreak": "other", "é": "other",
		strings.Repeat("a", 129): "other", strings.Repeat("a", 128): strings.Repeat("a", 128),
	}
	for name, want := range names {
		facts := RunFacts{ID: "r", Stages: []runnerv1.StageResult{{
			Name: "s", State: "succeeded", StartedAt: t0,
			Agents: []runnerv1.Agent{{Name: "a", Harness: "claude", Tools: []runnerv1.ToolCall{{Name: name, StartedAt: t0}}}},
		}}}
		spans := RunSpans(trace, facts)
		tool := spans[len(spans)-1]
		if got := attrs(tool)[attrToolName]; got != want || tool.Name != "execute_tool "+want {
			t.Errorf("tool %q: attribute %v, span %q, want %q", name, got, tool.Name, want)
		}
	}
}

// Times a runner reports are clamped to the run, so a child never starts before or ends
// after its run and no time is far enough out to wrap when it is encoded.
func TestSpansStayInsideTheRun(t *testing.T) {
	start, end := t0, t0.Add(time.Hour)
	facts := RunFacts{ID: "r", Started: start, Ended: end, Stages: []runnerv1.StageResult{{
		Name: "s", State: "succeeded", StartedAt: start.Add(-48 * time.Hour), DurationMillis: 1 << 50,
		Agents: []runnerv1.Agent{{
			Name: "a", Harness: "claude", StartedAt: time.Date(1, 1, 1, 0, 0, 1, 0, time.UTC), EndedAt: time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC),
			Tools: []runnerv1.ToolCall{{Name: "Bash", StartedAt: start.Add(-time.Hour), EndedAt: end.Add(time.Hour)}, {Name: "Edit"}},
		}},
	}}}
	spans := RunSpans(trace, facts)
	if len(spans) != 5 {
		t.Fatalf("got %d spans", len(spans))
	}
	for _, span := range spans {
		if span.Start.Before(start) || span.End.After(end) || span.End.Before(span.Start) {
			t.Errorf("span %q is %s to %s, outside the run %s to %s", span.Name, span.Start, span.End, start, end)
		}
	}
}
