// Package harness runs a coding agent, such as Claude Code, Codex, Pi or agy, inside
// a step. Each harness builds the agent's command. It turns the agent's
// machine output into lines a person can follow during a run. It writes one
// line per message or action, and a summary at the end. Any line a harness does not
// know passes through unchanged. A harness whose Agent Client Protocol
// adapter is installed runs through the adapter instead, with the same lines.
package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

// ActionPrefix starts every line that names an action the agent took. The web
// app shows the latest one as what a running job does now.
const ActionPrefix = "▸ "

// maxLine bounds a line of agent output. A tool result can hold a whole file.
const maxLine = 16 << 20

// Tokens counts input, output and cache tokens together.
type Usage struct {
	Tokens      int64                `json:"tokens"`
	Cost        float64              `json:"cost"`
	CostUnknown bool                 `json:"cost_unknown,omitempty"`
	Model       string               `json:"-"`
	Agents      []runnerv1.Agent     `json:"agents,omitempty"`
	UsageLimit  *runnerv1.UsageLimit `json:"usage_limit,omitempty"`

	// Input and Output are nil when the harness reports no split. CachedInput counts
	// the input tokens read from the provider's cache, which Input includes.
	Input, Output *int64                `json:"-"`
	CachedInput   *int64                `json:"-"`
	Tools         []runnerv1.ToolCall   `json:"-"`
	ToolsDropped  int                   `json:"-"`
	Repeats       []runnerv1.ToolRepeat `json:"-"`
	EndedAt       time.Time             `json:"-"`
	// A run whose agent exits 0 with work unfinished fails, as its turn may rest on
	// that work.
	Unfinished []string `json:"-"`
}

type Request struct {
	System  string
	Prompt  string
	Model   string
	Effort  string
	Advisor string
}

type Harness interface {
	Command(Request) (args []string, stdin string)
	Format(r io.Reader, w io.Writer, cwd string, meter Meter) (*Usage, error)
}

type Spec struct {
	// Name is also the name of the harness's program, because runners find and probe a harness by it.
	Name            string
	Title           string
	CommandRequired bool
	// Efforts are weakest first.
	Efforts         []string
	Advisor         bool
	ModelExamples   []string
	line            Harness
	env             []string
	effortFromAgent bool
	effortEnv       string
	noCost          bool
}

func (s Spec) effortOverridden(effort string, getenv func(string) string) string {
	if effort == "" || s.effortEnv == "" {
		return ""
	}
	set := getenv(s.effortEnv)
	if set == "" || set == effort {
		return ""
	}
	return fmt.Sprintf("effort %s is overridden by %s=%s in the runner's environment", effort, s.effortEnv, set)
}

// specs are the harnesses Jidoka runs, sorted by name.
var specs = []Spec{
	{Name: "acp", CommandRequired: true, effortFromAgent: true},
	{Name: "agy", Title: "Antigravity", line: Agy{}, ModelExamples: []string{"gemini-4-neon-high"}, noCost: true},
	{Name: "claude", Title: "Claude Code", line: Claude{}, ModelExamples: []string{"sonnet", "opus", "haiku"}, env: claudeEnv, Efforts: []string{"low", "medium", "high", "xhigh", "max"}, effortEnv: "CLAUDE_CODE_EFFORT_LEVEL", Advisor: true},
	{Name: "codex", Title: "Codex", line: Codex{}, ModelExamples: []string{"gpt-5-codex", "gpt-5"}, noCost: true, Efforts: []string{"low", "medium", "high", "xhigh", "max", "ultra"}},
	{Name: "pi", Title: "Pi", line: Pi{}, ModelExamples: []string{"claude-sonnet-4-5"}, Efforts: []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}},
}

func lookup(name string) (Spec, bool) {
	at := slices.IndexFunc(specs, func(spec Spec) bool { return spec.Name == name })
	if at < 0 {
		return Spec{}, false
	}
	return specs[at], true
}

func specOf(name string) (Spec, bool) {
	if _, acp := ACPProgram(name); acp {
		name = "acp"
	}
	return lookup(name)
}

const acpPrefix = "acp:"

func ACPHarness(program string) string { return acpPrefix + program }

func ACPProgram(name string) (string, bool) { return strings.CutPrefix(name, acpPrefix) }

var programName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func ValidateRunnerHarness(name string) error {
	program, acp := ACPProgram(name)
	switch {
	case slices.Contains(Names(), name):
	case !acp:
		return fmt.Errorf("harness must be one of %s or acp:<program>, not %q", strings.Join(Names(), ", "), name)
	case !programName.MatchString(program):
		return fmt.Errorf("the program in %q must be a plain name: letters, digits and . _ -, starting with a letter or digit", name)
	}
	return nil
}

func title(name string) string {
	spec, _ := lookup(name)
	return spec.Title
}

func Title(name string) string {
	if program, acp := ACPProgram(name); acp {
		return program
	}
	if spec, ok := lookup(name); ok && spec.Title != "" {
		return spec.Title
	}
	return name
}

// The web app's transcript reads this line.
func startLine(title, model string) string {
	if model == "" {
		return title + " started"
	}
	return title + " started with " + model
}

func Installed(lookPath func(string) (string, error)) []string {
	installed := []string{}
	for _, name := range Names() {
		if _, err := lookPath(name); err == nil {
			installed = append(installed, name)
		}
	}
	return installed
}

// Known leaves out acp, which only a factory names.
func Known() []Spec {
	return slices.DeleteFunc(slices.Clone(specs), func(spec Spec) bool { return spec.line == nil })
}

func Names() []string {
	names := make([]string, 0, len(specs))
	for _, spec := range Known() {
		names = append(names, spec.Name)
	}
	return names
}

func eachLine(r io.Reader, w io.Writer, cwd string, handle func(line string) ([]string, bool)) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), maxLine)
	for scanner.Scan() {
		line := scanner.Text()
		out, known := handle(line)
		if !known {
			out = []string{line}
		} else {
			for i, text := range out {
				out[i] = unlinkFiles(cwd, text)
			}
		}
		for _, text := range out {
			if _, err := fmt.Fprintln(w, text); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

func firstLine(text string, limit int) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	runes := []rune(line)
	if len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return line
}

func relative(cwd, file string) string {
	if rel, err := filepath.Rel(cwd, file); err == nil && cwd != "" && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return file
}

var fileLink = regexp.MustCompile("file://[^\\s()<>\\[\\]\"'`]+")

func unlinkFiles(cwd, text string) string {
	cwd = filepath.Clean(cwd)
	if cwd == "." || cwd == "/" || !strings.Contains(text, "file://") {
		return text
	}
	var out strings.Builder
	last := 0
	for _, at := range fileLink.FindAllStringIndex(text, -1) {
		start, end := at[0], at[1]
		if start > 0 && !isLinkBoundary(text[start-1]) {
			continue
		}
		link := strings.TrimRight(text[start:end], ".,;:!?")
		file := strings.TrimPrefix(link, "file://")
		var path string
		switch {
		case file == cwd:
			path = "."
		case strings.HasPrefix(file, cwd+"/"):
			// A link to the workspace itself may end with slashes.
			if path = strings.TrimLeft(strings.TrimPrefix(file, cwd+"/"), "/"); path == "" {
				path = "."
			}
		default:
			continue
		}
		out.WriteString(text[last:start])
		out.WriteString(path)
		last = start + len(link)
	}
	out.WriteString(text[last:])
	return out.String()
}

func isLinkBoundary(b byte) bool {
	return strings.IndexByte(" \t\n([<\"'`*_", b) >= 0
}

func (u Usage) plus(more Usage) *Usage {
	sum := u
	sum.Tokens += more.Tokens
	sum.Cost += more.Cost
	sum.CostUnknown = u.CostUnknown || more.CostUnknown
	add := func(a, b *int64) *int64 {
		if a == nil && b == nil {
			return nil
		}
		var total int64
		for _, each := range []*int64{a, b} {
			if each != nil {
				total += *each
			}
		}
		return &total
	}
	sum.Input, sum.Output, sum.CachedInput = add(u.Input, more.Input), add(u.Output, more.Output), add(u.CachedInput, more.CachedInput)
	return &sum
}

func addUsage(path string, usage Usage) {
	earlier := readUsage(path)
	earlier.Tokens += usage.Tokens
	earlier.Cost += usage.Cost
	earlier.CostUnknown = earlier.CostUnknown || usage.CostUnknown
	if usage.UsageLimit != nil {
		earlier.UsageLimit = usage.UsageLimit
	}
	if last := len(earlier.Agents) - 1; last >= 0 {
		agent := &earlier.Agents[last]
		if usage.Model != "" && agent.Model == "" {
			agent.Model = usage.Model
		}
		agent.EndedAt = usage.EndedAt
		agent.InputTokens, agent.OutputTokens, agent.CachedInputTokens = usage.Input, usage.Output, usage.CachedInput
		agent.Tools, agent.ToolsDropped, agent.Repeats = usage.Tools, usage.ToolsDropped, usage.Repeats
	}
	writeUsage(path, earlier)
}

func recordAgent(path string, agent runnerv1.Agent, now func() time.Time) {
	agent.StartedAt = now().UTC()
	usage := readUsage(path)
	usage.Agents = append(usage.Agents, agent)
	writeUsage(path, usage)
}

func withModel(usage *Usage, model string) *Usage {
	if model == "" {
		return usage
	}
	if usage == nil {
		usage = &Usage{}
	}
	usage.Model = model
	return usage
}

func readUsage(path string) Usage {
	var usage Usage
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &usage)
	}
	return usage
}

func writeUsage(path string, usage Usage) {
	if data, err := json.Marshal(usage); err == nil {
		_ = os.WriteFile(path, data, 0o600)
	}
}

type Formatter func(r io.Reader, w io.Writer, cwd string, meter Meter) (*Usage, error)

// Each call gives the whole total, not what was added.
type Meter func(Usage)

func metered(meter Meter, usage *Usage) {
	if meter != nil && usage != nil {
		meter(*usage)
	}
}

// Run returns contract.ExitUsageLimit when a usage limit stopped the agent,
// whatever it exited with, and 1 when it exited 0 with background work
// unfinished.
func Run(ctx context.Context, format Formatter, command []string, stdin io.Reader, stdout, stderr io.Writer, usagePath string) (int, error) {
	return run(ctx, format, command, nil, stdin, stdout, stderr, usagePath, nil, nil, time.Now)
}

func run(ctx context.Context, format Formatter, command, env []string, stdin io.Reader, stdout, stderr io.Writer, usagePath string, prices []runnerv1.Price, meter Meter, now func() time.Time) (int, error) {
	if len(command) == 0 {
		return 2, errors.New("name the agent command after --")
	}
	process := exec.CommandContext(ctx, command[0], command[1:]...)
	if len(env) > 0 {
		process.Env = append(os.Environ(), env...)
	}
	process.Stdin = stdin
	process.Stderr = stderr
	output, err := process.StdoutPipe()
	if err != nil {
		return 1, err
	}
	if err := process.Start(); err != nil {
		return 127, err
	}
	cwd, _ := os.Getwd()
	usage, formatErr := format(output, stdout, cwd, meter)
	if formatErr != nil {
		_, _ = io.Copy(io.Discard, output)
	}
	waitErr := process.Wait()
	recordEnd(usagePath, usage, prices, now)
	if usage != nil && usage.UsageLimit != nil && ctx.Err() == nil {
		return contract.ExitUsageLimit, nil
	}
	var exit *exec.ExitError
	if errors.As(waitErr, &exit) {
		return exit.ExitCode(), nil
	}
	if waitErr != nil {
		return 1, waitErr
	}
	if formatErr != nil {
		return 1, formatErr
	}
	if usage != nil && len(usage.Unfinished) > 0 {
		return 1, nil
	}
	return 0, nil
}

func recordEnd(usagePath string, usage *Usage, prices []runnerv1.Price, now func() time.Time) {
	if usagePath == "" {
		return
	}
	agents := readUsage(usagePath).Agents
	if usage == nil && len(agents) == 0 {
		return
	}
	if usage == nil {
		usage = &Usage{}
	}
	models := []string{usage.Model}
	if len(agents) > 0 {
		models = append(models, agents[len(agents)-1].Model)
	}
	price(usage, prices, models)
	usage.EndedAt = now().UTC()
	addUsage(usagePath, *usage)
}

// The harness's own cost always stands.
func price(usage *Usage, prices []runnerv1.Price, models []string) {
	if !usage.CostUnknown || usage.Input == nil || usage.Output == nil {
		return
	}
	for _, model := range models {
		found, ok := runnerv1.PriceOf(prices, model)
		if model == "" || !ok {
			continue
		}
		var cached int64
		if usage.CachedInput != nil {
			cached = *usage.CachedInput
		}
		usage.Cost += found.Cost(*usage.Input, cached, *usage.Output)
		usage.CostUnknown = false
		return
	}
}
