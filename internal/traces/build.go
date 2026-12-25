package traces

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// Only names, IDs, states, times, models and counts become attributes. Text that
// a person or a model wrote, an error's text and a secret never do.
const (
	attrOperation    = "gen_ai.operation.name"
	attrAgentName    = "gen_ai.agent.name"
	attrProvider     = "gen_ai.provider.name"
	attrModel        = "gen_ai.request.model"
	attrInputTokens  = "gen_ai.usage.input_tokens"
	attrOutputTokens = "gen_ai.usage.output_tokens"
	attrToolName     = "gen_ai.tool.name"
)

type JobFacts struct {
	ID       string
	Repo     string
	Pipeline string
	Origin   string
	State    string
	Created  time.Time
	Ended    time.Time
}

type RunFacts struct {
	ID      string
	State   string
	Started time.Time
	Ended   time.Time
	Stages  []runnerv1.StageResult
}

var failedStates = map[string]bool{"failed": true, "timed_out": true}

func statusOf(state string) Status {
	if failedStates[state] {
		return Status{Code: Error, Description: state}
	}
	return Status{}
}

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

const (
	maxStages         = 256
	maxAgentsPerStage = 64
)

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

// The runner's evidence is untrusted, so a name can be huge or hold a secret.
const maxNameBytes = 128

func clip(text string) string {
	if len(text) <= maxNameBytes {
		return text
	}
	return strings.ToValidUTF8(text[:maxNameBytes], "")
}

// A model writes the tool name, so a span carries it only when it has this form.
var toolNameForm = regexp.MustCompile(`^[A-Za-z0-9_.:/-]{1,128}$`)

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

var providers = map[string]string{"claude": "anthropic", "codex": "openai", "agy": "gcp.gemini"}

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
	options := runnerv1.AgentOptions(agent.ReportedOptions)
	for _, option := range options.EachOption() {
		switch value := *option.Value; {
		case value == "" || option.Name == "harness":
		case option.Name == "model":
			attrs = append(attrs, String(attrModel, clip(value)))
		default:
			attrs = append(attrs, String("jidoka.agent."+option.Name, clip(value)))
		}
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
