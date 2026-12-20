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
)

// ActionPrefix starts every line that names an action the agent took. The web
// app shows the latest one as what a running job does now.
const ActionPrefix = "▸ "

// maxLine bounds a line of agent output. A tool result can hold a whole file.
const maxLine = 16 << 20

// Usage is what a run reported spending. Tokens counts input, output and
// cache tokens together.
type Usage struct {
	Tokens int64   `json:"tokens"`
	Cost   float64 `json:"cost"`
	// CostUnknown is true when an agent spent tokens but its harness reports
	// no cost, so Cost leaves part of the spend out.
	CostUnknown bool `json:"cost_unknown,omitempty"`
	// Model is the model the harness said it started with. It fills in the
	// model of an agent that left the choice to its harness.
	Model  string           `json:"-"`
	Agents []runnerv1.Agent `json:"agents,omitempty"`
	// UsageLimit is the usage limit that stopped an agent of the step, when
	// one did. Run then exits runnerv1.ExitUsageLimit.
	UsageLimit *runnerv1.UsageLimit `json:"usage_limit,omitempty"`

	// What one agent reported, for addUsage to put on the step's last agent.
	// A formatter sets Input, Output, CachedInput, Tools, ToolsDropped and
	// Repeats, and Run sets EndedAt. Input and Output are nil when the harness
	// reports no split. CachedInput counts the input tokens read from the
	// provider's cache, which Input includes, and is nil when the harness
	// reports none apart.
	Input, Output *int64                `json:"-"`
	CachedInput   *int64                `json:"-"`
	Tools         []runnerv1.ToolCall   `json:"-"`
	ToolsDropped  int                   `json:"-"`
	Repeats       []runnerv1.ToolRepeat `json:"-"`
	EndedAt       time.Time             `json:"-"`
	// Unfinished names the background work the harness stopped, or left
	// running, after the agent ended its turn. A run whose agent exits 0
	// with work unfinished fails, as its turn may rest on that work.
	Unfinished []string `json:"-"`
}

type Request struct {
	// System is the agent's instructions: Jidoka's rules and the agent
	// file's prompt.
	System string
	// Prompt is the job's prompt, which other people wrote.
	Prompt string
	// Model is the model to ask for, Effort how hard it thinks and Advisor
	// the model it may consult. Empty means the harness's default.
	Model   string
	Effort  string
	Advisor string
}

type Harness interface {
	// Command is the agent's argv and what to send on its stdin.
	Command(Request) (args []string, stdin string)
	// Format copies the agent's output from r to w as readable lines, and
	// returns the usage it reported, if any. It calls meter, when set, with
	// what the agent has spent so far each time the stream says.
	Format(r io.Reader, w io.Writer, cwd string, meter Meter) (*Usage, error)
}

// Spec is a harness an agent file may name. Every check of a harness name
// reads specs.
type Spec struct {
	// Name is what an agent file's harness: says.
	Name string
	// Title names the harness in the first line of its log. The web app
	// names it the same. An acp agent's title is "<program> (ACP)".
	Title string
	// CommandRequired says the agent file must give command:, the program
	// that runs the agent and its arguments. Only acp needs one.
	CommandRequired bool
	// line is the harness's own command line and the formatter of its
	// stream. Its program has the harness's name. acp has none: it runs
	// whatever program its file names through the ACP client.
	line Harness
	// env is what the harness's program runs with, on top of the runner's
	// environment: on its command line and through its adapter.
	env []string
	// efforts are the levels effort: may take, weakest first. A harness with
	// none has no such setting, unless effortFromAgent says the agent names
	// its levels once its session starts.
	efforts         []string
	effortFromAgent bool
	// effortEnv is the variable that, set on the runner, wins over the effort
	// Jidoka asks for.
	effortEnv string
	// advisor says the harness can consult a second model.
	advisor bool
	// noCost says the harness never reports what an agent cost, so only a
	// price can hold it to a budget in dollars.
	noCost bool
}

// effortOverridden is the line a step's log gets when the runner's environment
// sets another effort than the one asked for, or "".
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
	{Name: "agy", Title: "Antigravity", line: Agy{}, noCost: true},
	{Name: "claude", Title: "Claude Code", line: Claude{}, env: claudeEnv, efforts: []string{"low", "medium", "high", "xhigh", "max"}, effortEnv: "CLAUDE_CODE_EFFORT_LEVEL", advisor: true},
	{Name: "codex", Title: "Codex", line: Codex{}, noCost: true, efforts: []string{"low", "medium", "high", "xhigh", "max", "ultra"}},
	{Name: "pi", Title: "Pi", line: Pi{}, efforts: []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}},
}

func lookup(name string) (Spec, bool) {
	at := slices.IndexFunc(specs, func(spec Spec) bool { return spec.Name == name })
	if at < 0 {
		return Spec{}, false
	}
	return specs[at], true
}

// specOf is lookup for the harness an agent has once its file is read, which
// is acp:<program> for an acp agent.
func specOf(name string) (Spec, bool) {
	if _, acp := ACPProgram(name); acp {
		name = "acp"
	}
	return lookup(name)
}

// acpPrefix starts the harness name an acp agent has once its file is read,
// acp:<program>, which Factory.Needs lists and a runner offers.
const acpPrefix = "acp:"

func ACPHarness(program string) string { return acpPrefix + program }

// ACPProgram returns the program an acp agent's harness name names, and
// whether name is one.
func ACPProgram(name string) (string, bool) { return strings.CutPrefix(name, acpPrefix) }

// programName is what an acp agent's program may be called where a runner
// offers it: a plain name it finds on PATH.
var programName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ValidateRunnerHarness checks a harness a runner may offer: one in Names,
// or acp:<program> with a plain program name.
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

// Title names a harness as people read it, such as Claude Code. It names an
// acp agent by its program, and a harness Jidoka does not know by its name.
func Title(name string) string {
	if program, acp := ACPProgram(name); acp {
		return program
	}
	if spec, ok := lookup(name); ok && spec.Title != "" {
		return spec.Title
	}
	return name
}

// startLine is the first line of an agent's log, which the web app's
// transcript reads. It says what runs the agent, then the model when it is
// known.
func startLine(title, model string) string {
	if model == "" {
		return title + " started"
	}
	return title + " started with " + model
}

// Installed lists the harnesses whose program lookPath finds, sorted. Each
// harness's program has the harness's name.
func Installed(lookPath func(string) (string, error)) []string {
	installed := []string{}
	for _, name := range Names() {
		if _, err := lookPath(name); err == nil {
			installed = append(installed, name)
		}
	}
	return installed
}

// Names lists the harnesses whose program has the harness's name, sorted:
// the ones a runner looks for. acp is not one.
func Names() []string {
	names := make([]string, 0, len(specs))
	for _, spec := range specs {
		if spec.line != nil {
			names = append(names, spec.Name)
		}
	}
	return names
}

// eachLine calls handle for each line of r, and copies a line it does not
// handle to w. handle returns the lines to write and whether it knew the line.
// Links to files in cwd, in the lines handle writes, become paths in cwd.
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

// fileLink finds a file:// URL. It ends at a space or at a character that
// closes a link in Markdown, HTML or quotes.
var fileLink = regexp.MustCompile("file://[^\\s()<>\\[\\]\"'`]+")

// unlinkFiles turns file:// links to files in cwd into paths in cwd. An
// agent's links point at the runner's workspace, which a reader of the log
// cannot open. Other links, and file:// inside another URL, stay as they are.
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
		// Punctuation that ends a sentence is not part of the path.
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

// isLinkBoundary says whether a link can start after b. That is a space or
// punctuation that opens a link, not a letter or a slash of another URL.
func isLinkBoundary(b byte) bool {
	return strings.IndexByte(" \t\n([<\"'`*_", b) >= 0
}

// UsageFile is where Run leaves the usage, in the run's control directory.
// The runner reads it after the step and adds it to the step's result.
const UsageFile = "usage.json"

// plus is u with more spent in the same agent: every count added, and the cost
// unknown when either's is.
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

// addUsage adds usage to what earlier agents in the same step left at path,
// so a step that runs two agents reports both.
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

// recordAgent adds the agent about to run to the step's usage file, before it
// starts. So a step shows what ran it even when the agent fails or reports no
// usage. A step that runs two agents lists both.
func recordAgent(path string, agent runnerv1.Agent, now func() time.Time) {
	agent.StartedAt = now().UTC()
	usage := readUsage(path)
	usage.Agents = append(usage.Agents, agent)
	writeUsage(path, usage)
}

// withModel notes the model a harness started with on its usage, making the
// usage when the agent stopped before reporting any.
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

// Meter is told what an agent has spent so far, while it runs: its tokens,
// and its cost when the harness reports one. Each call gives the whole
// total, not what was added.
type Meter func(Usage)

// metered tells meter, when set, the running total usage.
func metered(meter Meter, usage *Usage) {
	if meter != nil && usage != nil {
		meter(*usage)
	}
}

// Run starts command with stdin, formats its stdout onto stdout, and passes
// its stderr through. It adds the reported usage to usagePath, when the agent
// reported any and usagePath is set. It returns the command's exit code, with
// two exceptions. It returns runnerv1.ExitUsageLimit when a usage limit
// stopped the agent, whatever it exited with. It returns 1 when it exited 0
// with background work unfinished.
func Run(ctx context.Context, format Formatter, command []string, stdin io.Reader, stdout, stderr io.Writer, usagePath string) (int, error) {
	return run(ctx, format, command, nil, stdin, stdout, stderr, usagePath, nil, nil, time.Now)
}

// run is Run with env added to the runner's environment, pricing an agent
// whose harness reports no cost by prices.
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
		return runnerv1.ExitUsageLimit, nil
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

// recordEnd adds what an agent reported to usagePath, when it is set, and
// stamps the agent's end. An agent that reported nothing still ended, when
// the step recorded it. An agent whose harness reported no cost is priced
// by prices.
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

// price puts a cost on usage when its harness reported none, from the price
// of the first of models that prices has. The harness's own cost always
// stands. Usage with no split of input and output tokens, or a model with no
// price, keeps its cost unknown.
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
