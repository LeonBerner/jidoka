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

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/egress"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forgeauth"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/ship"
)

const (
	maxControlFile = runnerv1.MaxControlFileBytes
	// maxUsageFile bounds usage.json, which holds up to runnerv1.MaxToolCalls tool calls for
	// each agent of a step, about 51 KB for one agent: more than a control file may hold.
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
	// ReadTokens is what steps read each repository in Request.Read with, in its
	// order.
	ReadTokens []string
	// Environment is the base environment: the allowlist, the runner's env and
	// the placeholders of its credentials.
	Environment []string
	// Access, when set, is how the steps reach HTTPS hosts through the runner's
	// egress proxy, which puts the credentials in.
	Access *egress.Access
	// SecretNames are the variables of Environment whose values run output
	// and reports never show, besides the forge token.
	SecretNames []string
	// Home is the steps' home, private to the run unless SharedHome.
	Home string
	// SharedHome says Home is the user's own, as in a login run without the
	// sandbox. The runner then writes no login into it, so the user's own
	// Codex login stays as it is.
	SharedHome bool
	// Seed, when set, copies the user's logins into Home before any step runs.
	Seed *HomeSeed
	// Jidoka is the program steps run as jidoka. Empty is this process's own
	// executable.
	Jidoka string
}

// Workspace is an empty directory, the control directory beside it and the
// complete environment of the steps. The control directory holds prompt.md,
// the factory's agents/, prompts/ and scripts/, and bin/, which holds only
// jidoka. A step can leave result.md there. bin/ and then scripts/ come first
// on PATH, so a step runs jidoka and a script by name. It is outside the
// workspace, so a clone into the workspace never commits it.
type Workspace struct {
	Directory   string
	Control     string
	Environment []string
	// SecretNames are the variables whose values run output and reports
	// never show: the forge tokens' and WorkspaceOptions.SecretNames.
	SecretNames []string
	// ReadOnly are the paths in the control directory a sandbox must keep
	// steps from changing: the factory's files and bin/. A step that could
	// change them could stand in for jidoka merge or the merge gate.
	ReadOnly []string
	// Sandbox, when set, confines every step.
	Sandbox Sandbox
	// User, when set, is the OS user every step and the git on the workspace
	// run as. It must own the run's directory: see Chown.
	User *syscall.Credential
	// RefreshToken, when set, gets the run a new token for its repository,
	// which the egress proxy then sends. It runs before each step, so no step
	// outlives the hour a GitHub App token lasts. The control plane first checks
	// that whoever the job acts for may still write to the repository, so a step
	// it returns an error for does not run.
	RefreshToken func(ctx context.Context) error
	// Protect, when set, is the sandbox with more paths in the control directory
	// that steps cannot change. The clones of the repositories the run may read
	// are such paths once a step has made them.
	Protect func(paths []string) Sandbox
	// Secrets, when set, are the values the egress proxy has sent for the run,
	// which run output and reports never show.
	Secrets func() []string
	Owners  *OwnerRecord
	// Warm says how the run's workspace started, in the line its first step
	// shows first (WarmStart.Line), or is empty.
	Warm string
}

// Nothing is cloned: checking out a repository is a step like any other.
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
	workspace := Workspace{Directory: paths[0], Control: paths[1], SecretNames: slices.Concat(forgeauth.TokenVariables, options.SecretNames)}
	for index := range request.Read {
		workspace.SecretNames = append(workspace.SecretNames, forgeauth.ReadTokenVariable(index))
	}
	if err := os.WriteFile(filepath.Join(workspace.Control, "prompt.md"), []byte(request.Prompt), 0o600); err != nil {
		return Workspace{}, err
	}
	if err := writeFiles(workspace.Control, request.Files); err != nil {
		return Workspace{}, err
	}
	if err := linkJidoka(workspace.Control, options.Jidoka); err != nil {
		return Workspace{}, err
	}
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

// Chown gives path, and everything below it, to user. It changes no link's
// target, and does nothing when user is nil. It works deepest first, so a
// directory stays the runner's until all it holds is given away: once user
// owns a directory, its steps could swap what is inside for a link.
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

// RemoveAll removes path and all it holds, as os.RemoveAll does, even what
// a step left in a directory it made read-only, as Go's module cache does.
// It makes each directory below path writable first, through a root no link
// leads out of, so it changes the mode of nothing outside path.
func RemoveAll(path string) error {
	if os.RemoveAll(path) == nil {
		return nil
	}
	if root, err := os.OpenRoot(path); err == nil {
		_ = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				_ = root.Chmod(name, 0o700)
			}
			return nil
		})
		_ = root.Close()
	}
	return os.RemoveAll(path)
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

// linkJidoka makes bin/jidoka in the control directory run jidoka, or this
// process's own executable when jidoka is empty, so a step runs the real
// jidoka whether or not it is installed on PATH.
func linkJidoka(control, jidoka string) error {
	if jidoka == "" {
		executable, err := os.Executable()
		if err != nil {
			return fmt.Errorf("find jidoka: %w", err)
		}
		jidoka = executable
	}
	bin := filepath.Join(control, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		return err
	}
	return os.Symlink(jidoka, filepath.Join(bin, "jidoka"))
}

// withScriptsOnPath puts bin/ and then the factory's scripts first on PATH.
// bin/ holds only jidoka, so no script and no PATH entry a step can write
// stands in for it. When a key is listed twice, a process sees the last
// value.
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
	if err := runnerv1.ValidateHeadSHA(request.HeadSHA); err != nil {
		return nil, err
	}
	environment := append([]string(nil), options.Environment...)
	environment = append(environment,
		"HOME="+options.Home,
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME="+request.GitName, "GIT_COMMITTER_NAME="+request.GitName,
		"GIT_AUTHOR_EMAIL="+request.GitEmail, "GIT_COMMITTER_EMAIL="+request.GitEmail,
		"JIDOKA_JOB_ID="+request.JobID,
		"JIDOKA_PIPELINE="+request.Pipeline,
		"JIDOKA_BRANCH="+request.Branch,
		"JIDOKA_BASE_BRANCH="+request.BaseBranch,
		"JIDOKA_BASE_REF="+runnerv1.RunBaseRef(request.BaseBranch, request.BaseSHA),
		"JIDOKA_DIR="+control,
	)
	if request.BaseSHA != "" {
		environment = append(environment, "JIDOKA_BASE_SHA="+request.BaseSHA)
	}
	if request.HeadSHA != "" {
		environment = append(environment, "JIDOKA_HEAD_SHA="+request.HeadSHA)
	}
	if request.ReplayPR > 0 {
		environment = append(environment, "JIDOKA_REPLAY_PR="+strconv.Itoa(request.ReplayPR))
	}
	if request.Issue != "" {
		environment = append(environment, "JIDOKA_ISSUE="+request.Issue)
	}
	if by := request.StartedBy; by != nil {
		environment = append(environment, runnerv1.StartedByEnv+"="+by.Login, runnerv1.StartedByEmailEnv+"="+by.Email, runnerv1.StartedFromEnv+"="+by.From)
	}
	if request.ParentJobID != "" {
		environment = append(environment, "JIDOKA_PARENT_JOB_ID="+request.ParentJobID)
	}
	if request.MergeSHA != "" {
		environment = append(environment, "JIDOKA_MERGE_SHA="+request.MergeSHA)
	}
	environment = withScriptsOnPath(environment, control)
	for _, name := range slices.Sorted(maps.Keys(request.Vars)) {
		if !varName.MatchString(name) {
			return nil, fmt.Errorf("invalid var name %q", name)
		}
		environment = append(environment, "JIDOKA_"+strings.ToUpper(name)+"="+request.Vars[name])
	}
	for _, name := range slices.Sorted(maps.Keys(request.Inputs)) {
		if !varName.MatchString(name) || name == "repo" {
			return nil, fmt.Errorf("invalid input name %q", name)
		}
		value := request.Inputs[name]
		if strings.ContainsRune(value, '\x00') {
			return nil, fmt.Errorf("invalid input value for %q: contains NUL byte", name)
		}
		environment = append(environment, "JIDOKA_INPUT_"+strings.ToUpper(name)+"="+value)
	}
	// After every variable a runner or a job names, so neither stands in for them.
	environment = append(environment, runnerv1.SecretNamesEnv+"="+strings.Join(options.SecretNames, ","))
	if request.PushGuard != nil {
		policy, err := json.Marshal(request.PushGuard)
		if err != nil {
			return nil, err
		}
		environment = append(environment, runnerv1.PushGuardEnv+"="+string(policy))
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
	environment = append(environment, runnerv1.PricesEnv+"="+prices)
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
		environment = slices.Concat(environment, credentials, home)
	}
	return environment, nil
}

// readEnvironment is what the credential helper needs to read each repository in
// request.Read, with tokens in the same order, and the variables that tell steps
// where the home repository is, and which projects a run in their home may read
// and which were left out.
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
			told = append(told, runnerv1.HomeRepoEnv+"="+repo.String(), runnerv1.HomeRepoDirEnv+"="+runnerv1.ReadDirectory(control, repo.String()), runnerv1.HomeRepoCommitEnv+"="+each.Commit)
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
		told = append(told, runnerv1.ReadReposEnv+"="+strings.Join(projects, " "))
	}
	if len(unreadable) > 0 {
		told = append(told, runnerv1.UnreadableReposEnv+"="+strings.Join(unreadable, " "))
	}
	return read, told, nil
}

// protectClones has the sandbox keep later steps from changing each clone of a
// repository the run may read that a step has made. jidoka checkout renames a
// clone into place whole, so one that is there is finished.
func (w *Workspace) protectClones(read []runnerv1.ReadRepository) {
	if w.Protect == nil {
		return
	}
	var made []string
	for _, each := range read {
		clone := runnerv1.ReadDirectory(w.Control, each.Repository)
		// Through a link, the sandbox would protect another path.
		if resolved, err := filepath.EvalSymlinks(clone); err == nil && resolved == clone {
			made = append(made, clone)
		}
	}
	if len(made) > 0 {
		w.Sandbox = w.Protect(made)
	}
}

// RunSteps runs the steps of a request in order in a prepared workspace. Each
// step is a new process, and only the workspace carries over. The run ends at
// the first step that exits non-zero or times out. No step can wait for a
// person. The run timeout covers all steps together.
func RunSteps(ctx context.Context, request runnerv1.RunRequest, workspace Workspace, dataDirectory string) RunResult {
	if !runnerv1.ValidRunID(request.RunID) {
		return RunResult{State: StateFailed, Error: fmt.Sprintf("invalid run ID %q", request.RunID)}
	}
	if len(request.Steps) == 0 {
		return RunResult{State: StateFailed, Error: "the pipeline has no steps"}
	}
	runDirectory := filepath.Join(dataDirectory, "runs", request.RunID)
	if err := createDurableDirectory(runDirectory); err != nil {
		return RunResult{State: StateFailed, Error: fmt.Sprintf("create run directory: %v", err)}
	}
	// Every step appends to one event log, so the sequence numbers stay
	// continuous for the whole run.
	log, err := newEventLogForSteps(filepath.Join(runDirectory, "events.jsonl"), len(request.Steps))
	if err != nil {
		return RunResult{State: StateFailed, Error: err.Error()}
	}
	log.opening = workspace.Warm

	output := RunResult{State: StateSucceeded}
	// secrets are every secret a step got or the egress proxy sent for it, the
	// forge tokens included, which the run's report never shows.
	secrets := workspace.secretValues()
	results := make([]runnerv1.StageResult, len(request.Steps))
	for index, step := range request.Steps {
		kind := "step"
		switch {
		case step.Gate != nil:
			kind = "gate"
		case step.Trigger != nil:
			kind = "trigger"
		}
		results[index] = runnerv1.StageResult{Name: step.Name, Kind: kind, State: runnerv1.StageSkipped}
	}
	resumeIdx := -1
	checkoutIdx := -1
	if request.ResumeFromStep != "" {
		resumeIdx = stepIndex(request.Steps, request.ResumeFromStep)
		if resumeIdx < 0 {
			_ = log.close()
			return RunResult{State: StateFailed, Error: fmt.Sprintf("resume step %q is not in the pipeline", request.ResumeFromStep), Stages: results}
		}
		checkoutIdx = stepIndex(request.Steps, "checkout")
	}
	restored := false
	var handedOver *runnerv1.Ship
	reviews := reviewLog{workspace: workspace}
	deadline := time.Now().Add(time.Duration(request.TimeoutMillis) * time.Millisecond)
	for index, step := range request.Steps {
		if resumeIdx >= 0 && index < resumeIdx && index != checkoutIdx {
			results[index].Outcome = runnerv1.StageOutcomeResumed
			continue
		}
		if resumeIdx >= 0 && index == resumeIdx && !restored {
			if restoreErr := restoreCheckpoint(ctx, workspace, request.Checkpoint, request.Repository, log); restoreErr != nil {
				output.State = StateFailed
				output.FailedStep = step.Name
				output.Error = fmt.Sprintf("restore checkpoint: %v", restoreErr)
				break
			}
			restored = true
			reviews.restored()
		}
		if step.Gate != nil {
			entry := &results[index]
			if errors.Is(ctx.Err(), context.Canceled) {
				entry.State = string(StateCancelled)
				entry.Error = "run cancelled"
				output.State = StateCancelled
				output.FailedStep = step.Name
				output.Error = fmt.Sprintf("step %s: %s", step.Name, entry.Error)
				break
			}
			_ = log.stepStarted(step.Name)
			var details string
			var extraFiles []string
			if step.Gate.Details != "" {
				if !runnerv1.ValidControlFileName(step.Gate.Details) {
					entry.State = string(StateFailed)
					entry.Error = fmt.Sprintf("invalid gate details filename %q", step.Gate.Details)
					output.State = StateFailed
					output.FailedStep = step.Name
					output.Error = fmt.Sprintf("step %s: %s", step.Name, entry.Error)
					break
				}
				var readErr error
				details, readErr = readControlFile(workspace.Control, step.Gate.Details)
				if readErr != nil {
					entry.State = string(StateFailed)
					entry.Error = fmt.Sprintf("read gate details %s: %v", step.Gate.Details, readErr)
					output.State = StateFailed
					output.FailedStep = step.Name
					output.Error = fmt.Sprintf("step %s: %s", step.Name, entry.Error)
					break
				}
				extraFiles = append(extraFiles, step.Gate.Details)
			}
			extraFiles = append(extraFiles, linkedJobFiles(request.Steps)...)
			cp, cpErr := captureCheckpoint(workspace, request.Branch, request.BaseBranch, step.Name, extraFiles...)
			if cpErr != nil {
				entry.State = string(StateFailed)
				if errors.Is(cpErr, errCheckpointTooLarge) {
					entry.Error = fmt.Sprintf("cannot pause at gate %s: workspace checkpoint exceeds the %d MiB limit (%v)", step.Name, runnerv1.MaxPatchBytes>>20, cpErr)
				} else {
					entry.Error = fmt.Sprintf("cannot pause at gate %s: capture workspace checkpoint: %v", step.Name, cpErr)
				}
				output.State = StateFailed
				output.FailedStep = step.Name
				output.Error = fmt.Sprintf("step %s: %s", step.Name, entry.Error)
				break
			}
			entry.State = runnerv1.StageWaiting
			output.State = StateWaiting
			output.GateStep = step.Name
			output.GateDetails = details
			output.Checkpoint = cp
			break
		}
		if step.Trigger != nil {
			entry := &results[index]
			if errors.Is(ctx.Err(), context.Canceled) {
				entry.State = string(StateCancelled)
				entry.Error = "run cancelled"
				output.State = StateCancelled
				output.FailedStep = step.Name
				output.Error = fmt.Sprintf("step %s: %s", step.Name, entry.Error)
				break
			}
			entry.StartedAt = time.Now().UTC()
			_ = log.stepStarted(step.Name)
			if step.Trigger.From != "" {
				asked, err := linkedJobs(workspace.Control, step)
				if err != nil {
					entry.State = string(StateFailed)
					entry.Error = err.Error()
					output.State = StateFailed
					output.FailedStep = step.Name
					output.Error = fmt.Sprintf("step %s: %s", step.Name, entry.Error)
					break
				}
				intent := linkedIntent(step.Trigger.From, asked.Jobs)
				_ = log.appendOutput("stdout", []byte(intent+"\n"))
				_ = log.append("step.trigger", "", intent)
				output.Triggers = append(output.Triggers, asked)
				entry.State = string(StateSucceeded)
				continue
			}
			intent := fmt.Sprintf("Trigger pipeline %s", step.Trigger.Pipeline)
			if len(step.Trigger.Vars) > 0 {
				parts := make([]string, 0, len(step.Trigger.Vars))
				for _, k := range slices.Sorted(maps.Keys(step.Trigger.Vars)) {
					parts = append(parts, fmt.Sprintf("%s=%s", k, step.Trigger.Vars[k]))
				}
				intent += " (" + strings.Join(parts, ", ") + ")"
			}
			_ = log.appendOutput("stdout", []byte(intent+"\n"))
			_ = log.append("step.trigger", "", intent)
			var vars map[string]string
			if len(step.Trigger.Vars) > 0 {
				vars = maps.Clone(step.Trigger.Vars)
			}
			output.Triggers = append(output.Triggers, runnerv1.TriggerRequest{
				Step:     step.Name,
				Pipeline: step.Trigger.Pipeline,
				Vars:     vars,
			})
			entry.State = string(StateSucceeded)
			continue
		}
		beforeResult, _ := readControlFile(workspace.Control, "result.md")
		// Only the step that fails says whether its push was held, or when
		// to try again.
		removeControlFile(workspace.Control, runnerv1.PushHeldFile)
		removeControlFile(workspace.Control, runnerv1.RetryAtFile)
		startedAt := time.Now().UTC()
		stderr := &lastLine{}
		_, merges := runnerv1.ParseMergeStep(step.Run)
		var refused error
		if workspace.RefreshToken != nil {
			refused = workspace.RefreshToken(ctx)
		}
		var result Result
		var shipped *runnerv1.Ship
		err := refused
		// A run that ended while it asked ends as runStep says.
		if refused == nil || ctx.Err() != nil {
			result, shipped, err = runStep(ctx, request, step, merges, workspace, dataDirectory, log, time.Until(deadline), stderr)
		}
		if result.State == "" {
			result.State = StateFailed
		}
		workspace.protectClones(request.Read)
		entry := &results[index]
		entry.State = string(result.State)
		entry.StartedAt = startedAt
		entry.DurationMillis = result.DurationMillis
		limit := stepUsage(workspace.Control, entry)
		reviews.stepEnded(step.Name)
		if result.State != StateSucceeded {
			output.State = result.State
			output.FailedStep = step.Name
			if err != nil {
				entry.Error = err.Error()
			}
			// A failed step's own last word on stderr is usually why it failed.
			if said := stderr.String(); said != "" && result.State == StateFailed {
				entry.Error = strings.TrimPrefix(entry.Error+": "+said, ": ")
			}
			if result.State == StateFailed {
				output.PushHeld = heldPush(workspace.Control)
				output.UsageLimit = usageLimit(workspace.Control, result.ExitCode, limit, time.Now())
			}
			// Keep an explanation the failing step left in result.md.
			if result.State == StateFailed || result.State == StateTimedOut {
				if summary, readErr := readControlFile(workspace.Control, "result.md"); readErr == nil && summary != "" && summary != beforeResult {
					output.Report = &runnerv1.Report{Outcome: runnerv1.OutcomeFailed, Summary: summary, FailedStep: step.Name}
				}
				// A merge gate run starts over at its head, so it keeps nothing to resume from.
				if request.HeadSHA == "" && canCheckpointStep(request.Steps, index) {
					cp, cpErr := captureCheckpoint(workspace, request.Branch, request.BaseBranch, step.Name, linkedJobFiles(request.Steps)...)
					if cpErr != nil {
						// The workspace is deleted after the run, so without a
						// checkpoint every earlier step's work is gone.
						entry.Error = strings.TrimPrefix(entry.Error+"; no checkpoint saved, so this run cannot resume: "+cpErr.Error(), "; ")
					}
					output.Checkpoint = cp
				}
			}
			output.Error = fmt.Sprintf("step %s: %s", step.Name, entry.Error)
			break
		}
		if merges {
			handedOver = shipped
		}
		if resumeIdx >= 0 && index == checkoutIdx && index < resumeIdx && !restored {
			if restoreErr := restoreCheckpoint(ctx, workspace, request.Checkpoint, request.Repository, log); restoreErr != nil {
				output.State = StateFailed
				output.FailedStep = request.Steps[resumeIdx].Name
				output.Error = fmt.Sprintf("restore checkpoint: %v", restoreErr)
				break
			}
			restored = true
			reviews.restored()
		}
	}
	if output.State == StateSucceeded && output.Report == nil {
		output.Report, err = finalReport(workspace.Control)
		if err != nil {
			output.State, output.Error = StateFailed, err.Error()
		}
	}
	if err := log.close(); err != nil && output.Error == "" {
		output.Error = err.Error()
	}
	output.Stages = results
	output.Patch = savedPatch(workspace.Control)
	output.Change = captureChange(workspace, request.BaseBranch, request.BaseSHA)
	output.Route = runRoute(workspace.Control)
	output.Holdout = runHoldout(workspace.Control)
	if output.State == StateSucceeded {
		output.Ship = handedOver
		output.LessonGroups, _ = readControlFile(workspace.Control, runnerv1.LessonGroupsFile)
	}
	secrets = append(secrets, workspace.secretValues()...)
	output.Reviews = reviews.report(secrets)
	maskResult(&output, secrets)
	return output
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

// maskResult masks secrets in what a run reports to people: its error, each
// step's error, its summary, its gate details, a lessons pass's groups, what
// its agent wrote in its route, its held-out tests' command and output and why
// its push was held, and drops a usage limit that names a secret. Its reviews
// come masked from reviewLog.report, which cuts them too.
func maskResult(result *RunResult, secrets []string) {
	result.Error = runnerv1.MaskSecrets(result.Error, secrets...)
	result.GateDetails = runnerv1.MaskSecrets(result.GateDetails, secrets...)
	result.LessonGroups = runnerv1.MaskSecrets(result.LessonGroups, secrets...)
	if route := result.Route; route != nil {
		route.Reason = runnerv1.MaskSecrets(route.Reason, secrets...)
		route.Invalid = runnerv1.MaskSecrets(route.Invalid, secrets...)
		for index := range route.Checks {
			route.Checks[index] = runnerv1.MaskSecrets(route.Checks[index], secrets...)
		}
	}
	if holdout := result.Holdout; holdout != nil {
		holdout.Output = runnerv1.MaskSecrets(holdout.Output, secrets...)
		for index := range holdout.Command {
			holdout.Command[index] = runnerv1.MaskSecrets(holdout.Command[index], secrets...)
		}
	}
	if held := result.PushHeld; held != nil {
		for index := range held.Findings {
			held.Findings[index] = runnerv1.MaskSecrets(held.Findings[index], secrets...)
		}
	}
	if result.Report != nil {
		result.Report.Summary = runnerv1.MaskSecrets(result.Report.Summary, secrets...)
	}
	if limit := result.UsageLimit; limit != nil && (runnerv1.MaskSecrets(limit.Harness, secrets...) != limit.Harness || runnerv1.MaskSecrets(limit.Kind, secrets...) != limit.Kind) {
		// A mask is no word a usage limit may hold, so a limit that names a
		// secret is dropped.
		result.UsageLimit = nil
	}
	for index := range result.Stages {
		result.Stages[index].Error = runnerv1.MaskSecrets(result.Stages[index].Error, secrets...)
	}
}

// runRoute is the route the run's agent left in route.json, read the way
// every control file is, or nil when it left none.
func runRoute(control string) *runnerv1.Route {
	body, err := readControlBytes(control, ship.RouteFile, runnerv1.MaxControlFileBytes)
	if err != nil {
		return &runnerv1.Route{Invalid: err.Error()}
	}
	if body == nil {
		return nil
	}
	route := ship.ReportRoute(body)
	return &route
}

// runHoldout is the holdout.json jidoka holdout left, read the way every
// control file is and checked by ship.ParseHoldout, or nil when it left none
// or none that is valid.
func runHoldout(control string) *runnerv1.Holdout {
	body, err := readControlBytes(control, ship.HoldoutFile, runnerv1.MaxControlFileBytes)
	if err != nil || body == nil {
		return nil
	}
	holdout, err := ship.ParseHoldout(body)
	if err != nil {
		return nil
	}
	return &holdout
}

// heldPush is the push-held.json jidoka push left when it held the step's
// push, read the way every control file is and checked by ship.ParsePushHeld,
// or nil when the step left none or none that is valid.
func heldPush(control string) *runnerv1.PushHeld {
	body, err := readControlBytes(control, runnerv1.PushHeldFile, runnerv1.MaxControlFileBytes)
	if err != nil || body == nil {
		return nil
	}
	held, err := ship.ParsePushHeld(body)
	if err != nil {
		return nil
	}
	return &held
}

// savedPatch is the change a step saved in the control directory because it
// could not push it, or nil. The workspace is removed after the run, so this is
// the only copy. A patch over runnerv1.MaxPatchBytes, or one that is not a
// regular file, is not kept.
func savedPatch(control string) []byte {
	body, err := readControlBytes(control, runnerv1.PatchFile, runnerv1.MaxPatchBytes)
	if err != nil || len(body) == 0 {
		return nil
	}
	return body
}

// stepUsage reads what the step's agent reported, which jidoka agent
// leaves in the control directory: its tokens and cost, and the agent,
// harness and model that ran, with their times and tool calls. It removes the
// file so the next step starts without it. A missing or unreadable file reports
// none, and agents that cannot be decoded do not cost the step its tokens and cost.
// It returns the usage limit an agent of the step reported, if any.
func stepUsage(control string, entry *runnerv1.StageResult) *runnerv1.UsageLimit {
	body, err := readControlBytes(control, harness.UsageFile, maxUsageFile)
	removeControlFile(control, harness.UsageFile)
	if err != nil || len(body) == 0 {
		return nil
	}
	var usage struct {
		harness.Usage
		// Agents hides Usage.Agents, so that reading the totals does not depend on it.
		Agents json.RawMessage `json:"agents"`
	}
	if json.Unmarshal(body, &usage) != nil {
		return nil
	}
	if json.Unmarshal(usage.Agents, &entry.Agents) != nil {
		entry.Agents = nil
	}
	if usage.Tokens < 0 || usage.Cost < 0 {
		return usage.UsageLimit
	}
	// A harness that reports no cost leaves it unknown, not free, whether or
	// not it reported tokens.
	entry.CostUnknown = usage.CostUnknown
	if usage.Tokens == 0 && usage.Cost == 0 {
		return usage.UsageLimit
	}
	entry.Tokens = &usage.Tokens
	if usage.Cost > 0 || !usage.CostUnknown {
		entry.Cost = &usage.Cost
	}
	return usage.UsageLimit
}

func finalReport(directory string) (*runnerv1.Report, error) {
	summary, err := readControlFile(directory, "result.md")
	if err != nil {
		return nil, err
	}
	if summary == "" {
		summary = defaultSummary
	}
	return &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: summary}, nil
}

// A missing file is empty.
func readControlFile(directory, name string) (string, error) {
	body, err := readControlBytes(directory, name, maxControlFile)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(body)), nil
}

// stepOverrideEnvironment builds a step's environment from the workspace base,
// replacing any inherited JIDOKA_HARNESS, JIDOKA_MODEL, JIDOKA_EFFORT,
// JIDOKA_ADVISOR or TRACEPARENT with the step's own (or omitting them when
// unset). TRACEPARENT is the step's span in
// its job's trace, so a tool that traces itself joins it.
func stepOverrideEnvironment(base []string, step runnerv1.Step) []string {
	own := []struct{ name, value string }{
		{"JIDOKA_HARNESS", step.Harness},
		{"JIDOKA_MODEL", step.Model},
		{"JIDOKA_EFFORT", step.Effort},
		{"JIDOKA_ADVISOR", step.Advisor},
		{"TRACEPARENT", step.TraceParent},
	}
	env := make([]string, 0, len(base)+len(own))
	for _, entry := range base {
		name, _, _ := strings.Cut(entry, "=")
		if !slices.ContainsFunc(own, func(variable struct{ name, value string }) bool { return variable.name == name }) {
			env = append(env, entry)
		}
	}
	for _, variable := range own {
		if variable.value != "" {
			env = append(env, variable.name+"="+variable.value)
		}
	}
	return env
}

// agentStep reports whether a step's whole command is jidoka agent <name>, as
// a pipeline's agent: step is. Other steps may call jidoka agent too, but also
// push or open a pull request, which needs the forge token.
func agentStep(run string) bool {
	words := strings.Fields(run)
	return len(words) == 3 && words[0] == "jidoka" && words[1] == "agent"
}

// runStep runs one command step. A merge step, whose whole command is jidoka
// merge, also returns the pull request it handed over, if any.
func runStep(ctx context.Context, request runnerv1.RunRequest, step runnerv1.Step, merges bool, workspace Workspace, dataDirectory string, log *eventLog, remaining time.Duration, stderr io.Writer) (Result, *runnerv1.Ship, error) {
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
	environment := stepOverrideEnvironment(workspace.Environment, step)
	if request.BaseSHA != "" && agentStep(step.Run) {
		// An eval job's agent gets no token to fetch what came after its
		// base commit, such as the change the job it replays made.
		environment = slices.DeleteFunc(environment, func(entry string) bool {
			name, _, _ := strings.Cut(entry, "=")
			return forgeauth.HoldsToken(name)
		})
	}
	// What a person allowed is the change the run resumes with, which this step
	// pushes. A later step's push may hold another, so it is checked again.
	if request.PushAllowedBy != "" && step.Name == request.ResumeFromStep {
		environment = append(environment, runnerv1.PushAllowedByEnv+"="+request.PushAllowedBy)
	}
	var handover *handoff
	var extraFiles []*os.File
	if merges {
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
		Command:       Command{Name: step.Name, Args: []string{"sh", "-e", "-c", step.Run}, Timeout: timeout, IdleTimeout: idle},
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

const (
	lastLineKept  = 4096
	lastLineShown = 300
)

// lastLine keeps the end of what a step writes, so a failed step's error can
// carry the last line it wrote.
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

// String is the last line that is not blank, or "" when there is none. A long
// line keeps its end, where a message usually says what went wrong.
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
