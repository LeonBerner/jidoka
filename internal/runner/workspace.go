package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/egress"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/forgeauth"
	"github.com/LeonBerner/tsune/internal/platform/mask"
	"github.com/LeonBerner/tsune/internal/ship"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

const (
	maxControlFile = runnerv1.MaxControlFileBytes
	// maxUsageFile bounds usage.json. The file holds up to runnerv1.MaxToolCalls tool calls for
	// each agent of a step. That is about 51 KB for one agent: more than a control file may hold.
	maxUsageFile   = 1 << 20
	defaultSummary = "Every step passed."
)

var varName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

const defaultPath = "/usr/local/bin:/usr/bin:/bin"

const certificates = "certificates"

type WorkspaceOptions struct {
	Request     runnerv1.RunRequest
	Root        string
	GitHubToken string
	AgentToken  string
	ReadTokens  []string
	Environment []string
	Access      *egress.Access
	SecretNames []string
	Home        string
	// With SharedHome, the runner writes no login into Home, so the user's own Codex
	// login stays as it is.
	SharedHome bool
	Seed       *HomeSeed
	// Tsune is the program steps run as tsune. Empty is this process's own
	// executable.
	Tsune string
}

// The control directory is outside the workspace, so a clone into the workspace
// never commits it.
type Workspace struct {
	Directory   string
	Control     string
	Environment []string
	SecretNames []string
	// A step that could change these paths could stand in for tsune merge or the
	// merge gate.
	ReadOnly []string
	Sandbox  Sandbox
	// User must own the run's directory: see Chown.
	User *syscall.Credential
	// RefreshToken runs before each step, so no step outlives the hour a GitHub App
	// token lasts. A step that it returns an error for does not run.
	RefreshToken func(ctx context.Context) error
	Protect      func(paths []string) Sandbox
	Secrets      func() []string
	Owners       *OwnerRecord
	Warm         string
	// EndStrays ends every process that the steps before a merge step left
	// running. Without a sandbox, such a process could otherwise write into the
	// hand-off pipe of the merge step.
	EndStrays func() error
	tsune     string
}

func PrepareWorkspace(options WorkspaceOptions) (Workspace, error) {
	request := options.Request
	if err := os.MkdirAll(options.Home, 0o700); err != nil {
		return Workspace{}, err
	}
	if options.Seed != nil {
		if err := seedHome(*options.Seed, options.Home); err != nil {
			return Workspace{}, err
		}
	}
	var paths [2]string
	for index, name := range []string{"workspace", "control"} {
		directory := filepath.Join(options.Root, name)
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return Workspace{}, err
		}
		canonical, err := filepath.EvalSymlinks(directory)
		if err != nil {
			return Workspace{}, err
		}
		paths[index] = canonical
	}
	workspace := Workspace{Directory: paths[0], Control: paths[1], SecretNames: slices.Concat(forgeauth.TokenVariables, []string{forgeauth.AgentTokenEnv}, options.SecretNames)}
	for index := range request.Read {
		workspace.SecretNames = append(workspace.SecretNames, forgeauth.ReadTokenVariable(index))
	}
	if err := os.WriteFile(filepath.Join(workspace.Control, contract.PromptFile), []byte(request.Prompt), 0o600); err != nil {
		return Workspace{}, err
	}
	if err := writeFiles(workspace.Control, request.Files); err != nil {
		return Workspace{}, err
	}
	tsune, err := linkTsune(workspace.Control, options.Tsune)
	if err != nil {
		return Workspace{}, err
	}
	workspace.tsune = tsune
	if options.Access != nil {
		environment, err := options.Access.Environment(options.Environment, filepath.Join(workspace.Control, certificates))
		if err != nil {
			return Workspace{}, err
		}
		options.Environment = environment
	}
	for _, name := range []string{"bin", "agents", "prompts", "scripts", "skills", certificates} {
		workspace.ReadOnly = append(workspace.ReadOnly, filepath.Join(workspace.Control, name))
	}
	environment, err := stepEnvironment(options, workspace.Control)
	if err != nil {
		return Workspace{}, err
	}
	workspace.Environment = environment
	if !options.SharedHome {
		if err := loginCodex(options.Environment, environment); err != nil {
			return Workspace{}, err
		}
	}
	return workspace, nil
}

// Chown works deepest first, so a directory stays the runner's until all it
// holds is given away. Once user owns a directory, its steps could swap what is
// inside for a link.
func Chown(path string, user *syscall.Credential) error {
	if user == nil {
		return nil
	}
	var found []string
	if err := filepath.WalkDir(path, func(each string, _ fs.DirEntry, err error) error {
		found = append(found, each)
		return err
	}); err != nil {
		return err
	}
	for _, each := range slices.Backward(found) {
		if err := os.Lchown(each, int(user.Uid), int(user.Gid)); err != nil {
			return err
		}
	}
	return nil
}

// RemoveAll makes each directory below path writable first, through a root no
// link leads out of, so it changes the mode of nothing outside path.
func RemoveAll(path string) error {
	if os.RemoveAll(path) == nil {
		return nil
	}
	if root, err := os.OpenRoot(path); err == nil {
		makeWritable(root)
		_ = root.Close()
	}
	return os.RemoveAll(path)
}

func makeWritable(root *os.Root) {
	_ = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			_ = root.Chmod(name, 0o700)
		}
		return nil
	})
}

func writeFiles(control string, files map[string]string) error {
	for path, body := range files {
		if !runnerv1.FilePath.MatchString(path) || strings.Contains(path, "..") {
			return fmt.Errorf("invalid factory file %q", path)
		}
		mode := os.FileMode(0o600)
		if strings.HasPrefix(path, "scripts/") {
			mode = 0o700
		}
		target := filepath.Join(control, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(target, []byte(body), mode); err != nil {
			return err
		}
	}
	return nil
}

func linkTsune(control, tsune string) (string, error) {
	if tsune == "" {
		executable, err := os.Executable()
		if err != nil {
			return "", fmt.Errorf("find tsune: %w", err)
		}
		tsune = executable
	}
	bin := filepath.Join(control, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		return "", err
	}
	return tsune, os.Symlink(tsune, filepath.Join(bin, "tsune"))
}

// bin/ holds only tsune, so no script and no PATH entry a step can write stands
// in for it.
func withScriptsOnPath(environment []string, control string) []string {
	path := defaultPath
	for _, entry := range environment {
		if value, ok := strings.CutPrefix(entry, "PATH="); ok && value != "" {
			path = value
		}
	}
	path = strings.Join([]string{filepath.Join(control, "bin"), filepath.Join(control, "scripts"), path}, string(os.PathListSeparator))
	return append(environment, "PATH="+path)
}

func stepEnvironment(options WorkspaceOptions, control string) ([]string, error) {
	request := options.Request
	if err := runnerv1.ValidateBaseBranch(request.BaseBranch); err != nil {
		return nil, err
	}
	if err := runnerv1.ValidateBaseSHA(request.BaseSHA); err != nil {
		return nil, err
	}
	if err := runnerv1.ValidateStartSHA(request.StartSHA); err != nil {
		return nil, err
	}
	if err := runnerv1.ValidateHeadSHA(request.HeadSHA); err != nil {
		return nil, err
	}
	// Only the run's own agents' token may stand in for its forge token.
	environment := slices.DeleteFunc(slices.Clone(options.Environment), func(entry string) bool {
		return strings.HasPrefix(entry, forgeauth.AgentTokenEnv+"=")
	})
	environment = append(environment,
		"HOME="+options.Home,
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME="+request.GitName, "GIT_COMMITTER_NAME="+request.GitName,
		"GIT_AUTHOR_EMAIL="+request.GitEmail, "GIT_COMMITTER_EMAIL="+request.GitEmail,
		contract.JobIDEnv+"="+request.JobID,
		contract.PipelineEnv+"="+request.Pipeline,
		contract.BranchEnv+"="+request.Branch,
		contract.BaseBranchEnv+"="+request.BaseBranch,
		contract.BaseRefEnv+"="+runBaseRef(request.BaseBranch, request.BaseSHA),
		contract.DirectoryEnv+"="+control,
	)
	if request.BaseSHA != "" {
		environment = append(environment, contract.BaseSHAEnv+"="+request.BaseSHA)
	}
	if request.StartSHA != "" {
		environment = append(environment, contract.StartSHAEnv+"="+request.StartSHA)
	}
	if request.HeadSHA != "" {
		environment = append(environment, contract.HeadSHAEnv+"="+request.HeadSHA)
	}
	if request.ReplayPR > 0 {
		environment = append(environment, contract.ReplayPREnv+"="+strconv.Itoa(request.ReplayPR))
	}
	if request.PullRequest > 0 {
		environment = append(environment, contract.PullRequestEnv+"="+strconv.Itoa(request.PullRequest))
	}
	if request.FailedCheck != "" {
		environment = append(environment, contract.FailedCheckEnv+"="+request.FailedCheck)
	}
	if request.Issue != "" {
		environment = append(environment, contract.IssueEnv+"="+request.Issue)
	}
	if request.PartOf != "" {
		environment = append(environment, contract.PartOfEnv+"="+request.PartOf)
	}
	if request.JobURL != "" {
		environment = append(environment, contract.JobURLEnv+"="+request.JobURL)
	}
	if request.ParentJobURL != "" {
		environment = append(environment, contract.ParentJobURLEnv+"="+request.ParentJobURL)
	}
	if by := request.StartedBy; by != nil {
		environment = append(environment, contract.StartedByEnv+"="+by.Login, contract.StartedByEmailEnv+"="+by.Email, contract.StartedFromEnv+"="+by.From)
	}
	if request.ParentJobID != "" {
		environment = append(environment, contract.ParentJobIDEnv+"="+request.ParentJobID)
	}
	if request.MergeSHA != "" {
		environment = append(environment, contract.MergeSHAEnv+"="+request.MergeSHA)
	}
	environment = withScriptsOnPath(environment, control)
	for _, name := range slices.Sorted(maps.Keys(request.Vars)) {
		if !varName.MatchString(name) {
			return nil, fmt.Errorf("invalid var name %q", name)
		}
		environment = append(environment, contract.VariablePrefix+strings.ToUpper(name)+"="+request.Vars[name])
	}
	for _, name := range slices.Sorted(maps.Keys(request.Inputs)) {
		if !varName.MatchString(name) || name == "repo" {
			return nil, fmt.Errorf("invalid input name %q", name)
		}
		value := request.Inputs[name]
		if strings.ContainsRune(value, '\x00') {
			return nil, fmt.Errorf("invalid input value for %q: contains NUL byte", name)
		}
		environment = append(environment, contract.InputPrefix+strings.ToUpper(name)+"="+value)
	}
	// After every variable a runner or a job names, so neither stands in for them.
	environment = append(environment, contract.SecretNamesEnv+"="+strings.Join(options.SecretNames, ","))
	if request.PushGuard != nil {
		policy, err := json.Marshal(request.PushGuard)
		if err != nil {
			return nil, err
		}
		environment = append(environment, contract.PushGuardEnv+"="+string(policy))
	}
	// Set even when the request has none, over any value of the runner's own.
	prices := ""
	if len(request.Prices) > 0 {
		if err := runnerv1.ValidatePrices(request.Prices); err != nil {
			return nil, err
		}
		encoded, err := json.Marshal(request.Prices)
		if err != nil {
			return nil, err
		}
		prices = string(encoded)
	}
	environment = append(environment, contract.PricesEnv+"="+prices)
	siblings, err := siblingsEnvironment(request.Siblings)
	if err != nil {
		return nil, err
	}
	environment = append(environment, contract.SiblingsEnv+"="+siblings)
	if request.Repository != "" {
		repo, err := forge.ParseRepo(request.Repository)
		if err != nil {
			return nil, err
		}
		read, home, err := readEnvironment(request, options.ReadTokens, control)
		if err != nil {
			return nil, err
		}
		credentials, err := forgeauth.StepEnvironment(options.GitHubToken, repo, ForgeEndpoint(request, repo), read...)
		if err != nil {
			return nil, err
		}
		agent, err := forgeauth.AgentEnvironment(options.AgentToken)
		if err != nil {
			return nil, err
		}
		environment = slices.Concat(environment, credentials, agent, home)
	}
	return environment, nil
}

func readEnvironment(request runnerv1.RunRequest, tokens []string, control string) ([]forgeauth.Readable, []string, error) {
	if len(tokens) != len(request.Read) {
		return nil, nil, fmt.Errorf("%d tokens for the %d repositories the run may read", len(tokens), len(request.Read))
	}
	var read []forgeauth.Readable
	var told, projects, unreadable []string
	for index, each := range request.Read {
		repo, err := forge.ParseRepo(each.Repository)
		if err != nil {
			return nil, nil, err
		}
		if err := runnerv1.ValidateReadCommit(each); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", repo, err)
		}
		read = append(read, forgeauth.Readable{Repo: repo, Token: tokens[index]})
		if each.Home {
			told = append(told, contract.HomeRepoEnv+"="+repo.String(), contract.HomeRepoDirEnv+"="+contract.ReadDirectory(control, repo.String()), contract.HomeRepoCommitEnv+"="+each.Commit)
		} else {
			projects = append(projects, repo.String())
		}
	}
	for _, each := range request.Unreadable {
		repo, err := forge.ParseRepo(each)
		if err != nil {
			return nil, nil, err
		}
		unreadable = append(unreadable, repo.String())
	}
	if len(projects) > 0 {
		told = append(told, contract.ReadReposEnv+"="+strings.Join(projects, " "))
	}
	if len(unreadable) > 0 {
		told = append(told, contract.UnreadableReposEnv+"="+strings.Join(unreadable, " "))
	}
	return read, told, nil
}

// The value is set even when it is empty, over any value of the runner's own,
// since tsune checkout --read --branch trusts it.
func siblingsEnvironment(siblings []runnerv1.Sibling) (string, error) {
	if len(siblings) == 0 {
		return "", nil
	}
	for _, sibling := range siblings {
		if err := runnerv1.ValidateSibling(sibling); err != nil {
			return "", err
		}
		if _, err := forge.ParseRepo(sibling.Repository); err != nil {
			return "", err
		}
	}
	encoded, err := json.Marshal(siblings)
	return string(encoded), err
}

// tsune checkout renames a clone into place whole, so a clone that is there is
// finished.
func (w *Workspace) protectClones(read []runnerv1.ReadRepository, siblings []runnerv1.Sibling) {
	if w.Protect == nil {
		return
	}
	var clones []string
	for _, each := range read {
		clones = append(clones, contract.ReadDirectory(w.Control, each.Repository))
	}
	for _, sibling := range siblings {
		if sibling.Branch != "" {
			clones = append(clones, contract.BranchDirectory(w.Control, sibling.Repository, sibling.Branch))
		}
	}
	var made []string
	for _, clone := range clones {
		// Through a link, the sandbox would protect another path.
		if resolved, err := filepath.EvalSymlinks(clone); err == nil && resolved == clone {
			made = append(made, clone)
		}
	}
	if len(made) > 0 {
		w.Sandbox = w.Protect(made)
	}
}

func (w Workspace) secretValues() []string {
	var values []string
	if w.Secrets != nil {
		values = w.Secrets()
	}
	for _, entry := range w.Environment {
		name, value, _ := strings.Cut(entry, "=")
		if value != "" && slices.Contains(w.SecretNames, name) {
			values = append(values, value)
		}
	}
	return values
}

// namedSecrets gives each secret the name that the push guard gives it. The guard
// does not know the other ones, so no person can allow them.
func (w Workspace) namedSecrets(atStart []string) []ship.Secret {
	var named []ship.Secret
	for _, name := range w.SecretNames {
		for _, entry := range w.Environment {
			if value, ok := strings.CutPrefix(entry, name+"="); ok && value != "" {
				named = append(named, ship.Secret{Name: name, Value: value})
			}
		}
	}
	for _, value := range slices.Concat(atStart, w.secretValues()) {
		if !slices.ContainsFunc(named, func(secret ship.Secret) bool { return secret.Value == value }) {
			named = append(named, ship.Secret{Name: "a secret of this run", Value: value})
		}
	}
	return named
}

func maskResult(result *runnerv1.Completion, secrets []string) {
	result.Error = mask.MaskSecrets(result.Error, secrets...)
	result.GateDetails = mask.MaskSecrets(result.GateDetails, secrets...)
	if route := result.Route; route != nil {
		route.Reason = mask.MaskSecrets(route.Reason, secrets...)
		route.Invalid = mask.MaskSecrets(route.Invalid, secrets...)
		for index := range route.Checks {
			route.Checks[index] = mask.MaskSecrets(route.Checks[index], secrets...)
		}
	}
	if holdout := result.Holdout; holdout != nil {
		holdout.Output = mask.MaskSecrets(holdout.Output, secrets...)
		for index := range holdout.Command {
			holdout.Command[index] = mask.MaskSecrets(holdout.Command[index], secrets...)
		}
	}
	if held := result.PushHeld; held != nil {
		for index := range held.Findings {
			held.Findings[index] = mask.MaskSecrets(held.Findings[index], secrets...)
		}
	}
	if result.Report != nil {
		result.Report.Summary = mask.MaskSecrets(result.Report.Summary, secrets...)
	}
	if cause := result.CheckCause; cause != nil {
		cause.Evidence = mask.MaskSecrets(cause.Evidence, secrets...)
		// A mask is no path, so a path that names a secret is dropped.
		cause.Paths = slices.DeleteFunc(cause.Paths, func(file string) bool { return mask.MaskSecrets(file, secrets...) != file })
	}
	if limit := result.UsageLimit; limit != nil && (mask.MaskSecrets(limit.Harness, secrets...) != limit.Harness || mask.MaskSecrets(limit.Kind, secrets...) != limit.Kind) {
		// A mask is no word a usage limit may hold, so a limit that names a
		// secret is dropped.
		result.UsageLimit = nil
	}
	for index := range result.Stages {
		result.Stages[index].Error = mask.MaskSecrets(result.Stages[index].Error, secrets...)
	}
}

func stepOverrideEnvironment(base []string, step runnerv1.Step) []string {
	own := append(contract.AgentOptionEnvironment(step.AgentOptions),
		contract.Variable{Name: "TRACEPARENT", Value: step.TraceParent},
		// Set by runStep, never inherited.
		contract.Variable{Name: contract.BudgetEnv})
	env := make([]string, 0, len(base)+len(own))
	for _, entry := range base {
		name, _, _ := strings.Cut(entry, "=")
		if !slices.ContainsFunc(own, func(variable contract.Variable) bool { return variable.Name == name }) {
			env = append(env, entry)
		}
	}
	for _, variable := range own {
		if variable.Value != "" {
			env = append(env, variable.Name+"="+variable.Value)
		}
	}
	return env
}

// Other steps may call tsune agent too, but also push or open a pull request,
// which needs the forge token.
func agentStep(run string) bool {
	words := strings.Fields(run)
	return len(words) == 3 && words[0] == "tsune" && words[1] == "agent"
}

func runStep(ctx context.Context, request runnerv1.RunRequest, step runnerv1.Step, budget *runnerv1.Budget, merges bool, workspace Workspace, dataDirectory string, log *eventLog, remaining time.Duration, stderr io.Writer) (Result, *runnerv1.Ship, error) {
	if remaining <= 0 {
		return Result{State: StateTimedOut}, nil, errors.New("the run timed out before this step started")
	}
	timeout := remaining
	if step.TimeoutMillis > 0 {
		timeout = min(timeout, time.Duration(step.TimeoutMillis)*time.Millisecond)
	}
	idle := runnerv1.DefaultIdleTimeout
	if step.IdleTimeoutMillis > 0 {
		idle = time.Duration(step.IdleTimeoutMillis) * time.Millisecond
	}
	if idle >= timeout {
		idle = 0
	}
	if err := log.stepStarted(step.Name); err != nil {
		return Result{}, nil, err
	}
	environment, err := withBudget(stepOverrideEnvironment(workspace.Environment, step), budget)
	if err != nil {
		return Result{}, nil, err
	}
	switch {
	case request.BaseSHA != "" && agentStep(step.Run):
		// An eval job's agent gets no token to fetch what came after its
		// base commit, such as the change the job it replays made.
		environment = slices.DeleteFunc(environment, func(entry string) bool {
			name, _, _ := strings.Cut(entry, "=")
			return forgeauth.HoldsToken(name)
		})
	case agentStep(step.Run):
		// An agent gets the token that only reads, so the forge refuses each
		// push or comment that the agent makes, by any means.
		environment = forgeauth.ForAgent(environment)
	}
	// What a person allowed is the change the run resumes with, which this step
	// pushes. A later step's push may hold another, so it is checked again.
	if request.PushAllowedBy != "" && step.Name == request.ResumeFromStep {
		environment = append(environment, contract.PushAllowedByEnv+"="+request.PushAllowedBy)
	}
	args := []string{"sh", "-e", "-c", step.Run}
	var handover *handoff
	var extraFiles []*os.File
	if merges {
		if workspace.EndStrays != nil {
			if err := workspace.EndStrays(); err != nil {
				return Result{}, nil, fmt.Errorf("end what the earlier steps left running: %w", err)
			}
		}
		args, environment = mergeCommand(workspace.tsune, step.Run, environment, workspace.Control)
		var err error
		if handover, err = openHandoff(); err != nil {
			return Result{}, nil, err
		}
		environment = append(environment, handover.environment())
		extraFiles = []*os.File{handover.writer}
	}
	result, err := Execute(ctx, Options{
		Environment:   environment,
		Prompt:        request.Prompt,
		RunID:         request.RunID,
		Command:       Command{Name: step.Name, Args: args, Timeout: timeout, IdleTimeout: idle},
		Directory:     workspace.Directory,
		DataDirectory: dataDirectory,
		Owners:        workspace.Owners,
		Stdout:        io.Discard,
		Stderr:        stderr,
		Sandbox:       workspace.Sandbox,
		User:          workspace.User,
		ExtraFiles:    extraFiles,
		Secrets:       workspace.secretValues(),
		log:           log,
	})
	var shipped *runnerv1.Ship
	if handover != nil {
		shipped = handover.ship()
	}
	return result, shipped, err
}

// A merge step runs tsune itself, with no shell. Its PATH leaves out bin/ and
// scripts/, so no program that an earlier step put there runs with the pipe.
// ParseMergeStep already checked the command.
func mergeCommand(tsune, run string, environment []string, control string) ([]string, []string) {
	words := strings.Fields(run)
	environment = slices.Clone(environment)
	for index, entry := range environment {
		if value, ok := strings.CutPrefix(entry, "PATH="); ok {
			kept := slices.DeleteFunc(filepath.SplitList(value), func(directory string) bool {
				return directory == filepath.Join(control, "bin") || directory == filepath.Join(control, "scripts")
			})
			environment[index] = "PATH=" + strings.Join(kept, string(os.PathListSeparator))
		}
	}
	for len(words) > 0 && words[0] != "tsune" {
		name, _, _ := strings.Cut(words[0], "=")
		environment = append(slices.DeleteFunc(environment, func(entry string) bool {
			return strings.HasPrefix(entry, name+"=")
		}), words[0])
		words = words[1:]
	}
	return append([]string{tsune}, words[1:]...), environment
}

const (
	lastLineKept  = 4096
	lastLineShown = 300
)

type lastLine struct {
	mu   sync.Mutex
	tail []byte
}

func (l *lastLine) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.tail = append(l.tail, p...)
	if extra := len(l.tail) - lastLineKept; extra > 0 {
		l.tail = append(l.tail[:0], l.tail[extra:]...)
	}
	return len(p), nil
}

// A long line keeps its end, where a message usually says what went wrong.
func (l *lastLine) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	text := strings.TrimRight(string(l.tail), " \t\r\n")
	if index := strings.LastIndexByte(text, '\n'); index >= 0 {
		text = text[index+1:]
	}
	text = strings.TrimSpace(text)
	if len(text) > lastLineShown {
		text = "…" + strings.ToValidUTF8(text[len(text)-lastLineShown:], "")
	}
	return text
}

// runBaseRef is what a run's steps branch from and diff against: the commit
// the job starts from when it has one, and else contract.BaseRef(baseBranch).
func runBaseRef(baseBranch, baseSHA string) string {
	if baseSHA != "" {
		return baseSHA
	}
	return contract.BaseRef(baseBranch)
}
