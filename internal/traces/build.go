package traces

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// Only names, IDs, states, times, models and counts become attributes. A prompt, a report,
// agent output, a tool's input or output, a gate's message or details, an error's text, a
// pipeline input and a secret never do: nothing in JobFacts, RunFacts or the runner's
// results is copied to a span unless a builder below names it. The gen_ai.* attributes
// follow the OpenTelemetry GenAI semantic conventions, and Jidoka's own are jidoka.*.
const (
	attrOperation    = "gen_ai.operation.name"
	attrAgentName    = "gen_ai.agent.name"
	attrProvider     = "gen_ai.provider.name"
	attrModel        = "gen_ai.request.model"
	attrInputTokens  = "gen_ai.usage.input_tokens"
	attrOutputTokens = "gen_ai.usage.output_tokens"
	attrToolName     = "gen_ai.tool.name"
)

// JobFacts is what the job span is built from.
type JobFacts struct {
	ID string
	// Repo is the repository's name and Pipeline the pipeline's. Origin is where the job
	// came from, such as web or linear.
	Repo     string
	Pipeline string
	Origin   string
	// State is the state the job moved to, which ends the span at Ended.
	State   string
	Created time.Time
	Ended   time.Time
}

// RunFacts is what a run's subtree is built from.
type RunFacts struct {
	ID      string
	State   string
	Started time.Time
	Ended   time.Time
	// Stages are the run's step results, one for each step of its pipeline, at the
	// position of the step. A step that never ran has the skipped state.
	Stages []runnerv1.StageResult
}

// failedStates are the states whose span ends in error.
var failedStates = map[string]bool{"failed": true, "timed_out": true}

func statusOf(state string) Status {
	if failedStates[state] {
		return Status{Code: Error, Description: state}
	}
	return Status{}
}

// JobSpan is the root span of a job's trace, from its creation to the move that ended it.
func JobSpan(trace TraceID, job JobFacts) Span {
	return Span{
		Trace: trace, ID: trace.SpanID("job"), Name: "job",
		Start: job.Created, End: job.Ended,
		Attrs: []Attr{
			String("jidoka.job.id", job.ID),
			String("jidoka.job.state", job.State),
			String("jidoka.job.repo", job.Repo),
			String("jidoka.job.pipeline", job.Pipeline),
			String("jidoka.job.origin", job.Origin),
		},
		Status: statusOf(job.State),
	}
}

// RunSpans is a run's span and everything under it: its steps, their agents and their
// agents' tool calls, parented to the job's span. A step that did not run has no span.
func RunSpans(trace TraceID, run RunFacts) []Span {
	started := run.Started
	if started.IsZero() {
		started = run.Ended
	}
	id := trace.SpanID("run", run.ID)
	spans := []Span{{
		Trace: trace, ID: id, Parent: trace.SpanID("job"), Name: "run",
		Start: started, End: run.Ended,
		Attrs: []Attr{
			String("jidoka.run.id", run.ID),
			String("jidoka.run.state", run.State),
		},
		Status: statusOf(run.State),
	}}
	// A runner's evidence is untrusted: a run reports as many steps as it likes.
	for position, stage := range run.Stages[:min(len(run.Stages), maxStages)] {
		if stage.State == runnerv1.StageSkipped || stage.StartedAt.IsZero() {
			continue
		}
		spans = append(spans, stepSpans(trace, run.ID, position, stage)...)
	}
	if !run.Started.IsZero() && !run.Ended.IsZero() && !run.Ended.Before(run.Started) {
		for i := range spans[1:] {
			confine(&spans[i+1], run.Started, run.Ended)
		}
	}
	return spans
}

// Bounds on what a run's evidence can add to its trace.
const (
	maxStages         = 256
	maxAgentsPerStage = 64
)

// confine moves a span's times into [from, to], so a time a runner made up neither wraps when
// it is encoded nor puts a child outside its run.
func confine(span *Span, from, to time.Time) {
	span.Start = earlier(later(span.Start, from), to)
	span.End = earlier(later(span.End, span.Start), to)
}

func earlier(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func stepSpans(trace TraceID, run string, position int, stage runnerv1.StageResult) []Span {
	path := stepPath(run, position)
	id := trace.SpanID(path...)
	end := stage.StartedAt.Add(time.Duration(stage.DurationMillis) * time.Millisecond)
	name := clip(stage.Name)
	spans := []Span{{
		Trace: trace, ID: id, Parent: trace.SpanID("run", run), Name: "step " + name,
		Start: stage.StartedAt, End: end,
		Attrs: []Attr{
			String("jidoka.step.name", name),
			String("jidoka.step.kind", clip(stage.Kind)),
			Int("jidoka.step.position", int64(position)),
			String("jidoka.step.state", clip(stage.State)),
		},
		Status: statusOf(stage.State),
	}}
	for n, agent := range stage.Agents[:min(len(stage.Agents), maxAgentsPerStage)] {
		spans = append(spans, agentSpans(trace, id, path, n, agent, stage.StartedAt, end)...)
	}
	return spans
}

// maxNameBytes bounds any name a runner reports that becomes part of a span, such as a
// tool's: the runner's evidence is untrusted, so a name can be huge or hold a secret.
const maxNameBytes = 128

// clip cuts text to maxNameBytes, on a character boundary.
func clip(text string) string {
	if len(text) <= maxNameBytes {
		return text
	}
	return strings.ToValidUTF8(text[:maxNameBytes], "")
}

// toolNameForm is what a tool's name looks like. A tool name is text a model wrote, and a span
// carries it only when it is a name.
var toolNameForm = regexp.MustCompile(`^[A-Za-z0-9_.:/-]{1,128}$`)

// toolName is the name a tool call's span carries, or other when what the runner reported is
// not a name.
func toolName(name string) string {
	if toolNameForm.MatchString(name) {
		return name
	}
	return "other"
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// providers is the gen_ai.provider.name of each harness. A harness not listed, such as
// Pi, which can run any provider's model, has none.
var providers = map[string]string{"claude": "anthropic", "codex": "openai", "agy": "gcp.gemini"}

// agentSpans is the span of one agent a step ran, and a span for each tool call it made.
// An agent whose runner reported no times takes its step's.
func agentSpans(trace TraceID, step SpanID, stepPath []string, n int, agent runnerv1.Agent, stepStart, stepEnd time.Time) []Span {
	start, end := agent.StartedAt, agent.EndedAt
	if start.IsZero() {
		start = stepStart
	}
	if end.IsZero() || end.Before(start) {
		end = later(stepEnd, start)
	}
	agentPath := append(slices.Clone(stepPath), "agent", strconv.Itoa(n))
	id := trace.SpanID(agentPath...)
	name := clip(agent.Name)
	attrs := []Attr{String(attrOperation, "invoke_agent"), String(attrAgentName, name), String("jidoka.agent.harness", clip(agent.Harness))}
	if provider, ok := providers[agent.Harness]; ok {
		attrs = append(attrs, String(attrProvider, provider))
	}
	if agent.Model != "" {
		attrs = append(attrs, String(attrModel, clip(agent.Model)))
	}
	// A runner's evidence is untrusted: a step can report more tools than the protocol allows.
	tools := agent.Tools[:min(len(agent.Tools), runnerv1.MaxToolCalls)]
	agent.ToolsDropped += len(agent.Tools) - len(tools)
	if agent.InputTokens != nil {
		attrs = append(attrs, Int(attrInputTokens, *agent.InputTokens))
	}
	if agent.OutputTokens != nil {
		attrs = append(attrs, Int(attrOutputTokens, *agent.OutputTokens))
	}
	if agent.ToolsDropped > 0 {
		attrs = append(attrs, Int("jidoka.agent.tools_dropped", int64(agent.ToolsDropped)))
	}
	spans := []Span{{Trace: trace, ID: id, Parent: step, Name: "invoke_agent " + name, Kind: Client, Start: start, End: end, Attrs: attrs}}
	for i, tool := range tools {
		name := toolName(tool.Name)
		toolStart, toolEnd := tool.StartedAt, tool.EndedAt
		if toolStart.IsZero() {
			toolStart = start
		}
		if toolEnd.IsZero() || toolEnd.Before(toolStart) {
			toolEnd = later(end, toolStart)
		}
		span := Span{
			Trace: trace, ID: trace.SpanID(append(slices.Clone(agentPath), "tool", strconv.Itoa(i))...), Parent: id, Name: "execute_tool " + name,
			Start: toolStart, End: toolEnd,
			Attrs: []Attr{String(attrOperation, "execute_tool"), String(attrToolName, name)},
		}
		if tool.Failed {
			span.Status = Status{Code: Error, Description: "failed"}
		}
		spans = append(spans, span)
	}
	return spans
}
