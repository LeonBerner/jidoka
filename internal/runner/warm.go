package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forgeauth"
)

const (
	// warmMetaFile is what a warm workspace records of its build.
	warmMetaFile = "warm.json"
	// warmBuildPrefix and warmTrashPrefix name a build under way and a warm
	// workspace being removed. Neither is ever copied into a run.
	warmBuildPrefix = ".build-"
	warmTrashPrefix = ".trash-"
	// minWarmSecret is the shortest secret value a build is checked for, the
	// shortest runnerv1 masks: a shorter one is too likely to be an ordinary
	// word in some file.
	minWarmSecret = 8
	// warmLockPoll is how often a wait for a lock looks again.
	warmLockPoll = 50 * time.Millisecond
)

// WarmStore keeps a runner's warm workspaces in
// <data_directory>/warm/<scope>/<project>/<key>/: the workspace/ and home/ a
// project's setup left, under the key the control plane gave it. The scope is
// the runner's image, or a fixed name, so a new image starts over.
//
// A key is absent, being built, or ready. A build holds its project's lock,
// so two runs build a key once, and renames its directory into place whole. A
// ready warm workspace never changes. A run copies it under a shared lock,
// and a removal waits for none: it skips one in use.
type WarmStore struct {
	root      string
	directory string
	// environment is what the git that clones gets: proxies and certificates.
	environment []string
	// cloneConfig is more git configuration for a clone (CloneFrom).
	cloneConfig [][2]string
}

// OpenWarmStore opens the warm workspaces of scope under dataDirectory, and
// sweeps what no run can use: the builds and removals a stopped runner left,
// and every other scope. Its directories let a step user pass through to the
// build it runs, and a ready warm workspace is the runner's alone.
func OpenWarmStore(dataDirectory, scope string, environment []string) (*WarmStore, error) {
	root := filepath.Join(dataDirectory, "warm")
	store := &WarmStore{root: root, directory: filepath.Join(root, digest(scope)), environment: slices.Clone(environment)}
	if err := os.MkdirAll(dataDirectory, 0o700); err != nil {
		return nil, fmt.Errorf("warm workspaces: %w", err)
	}
	for _, directory := range []string{root, store.directory} {
		if err := os.MkdirAll(directory, 0o711); err != nil {
			return nil, fmt.Errorf("warm workspaces: %w", err)
		}
		if err := os.Chmod(directory, 0o711); err != nil {
			return nil, fmt.Errorf("warm workspaces: %w", err)
		}
	}
	store.sweep()
	return store, nil
}

// CloneFrom makes the store's builds clone remote wherever they would clone
// url. Tests stand a local Git remote in for a forge with it.
func (s *WarmStore) CloneFrom(url, remote string) {
	s.cloneConfig = append(s.cloneConfig, [2]string{"url." + remote + ".insteadOf", url})
}

// Directory is where the store keeps its warm workspaces.
func (s *WarmStore) Directory() string { return s.root }

// Size is how many bytes the files of the store take, before the file
// system shares any blocks between copies. A file that a running runner
// removes as it is counted does not count.
func (s *WarmStore) Size() (int64, error) {
	var size int64
	err := filepath.WalkDir(s.root, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			var info fs.FileInfo
			if info, err = entry.Info(); err == nil {
				size += info.Size()
			}
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	})
	return size, err
}

// WarmBuild is what a runner kind gives a build of a warm workspace.
type WarmBuild struct {
	// Token clones the run's repository.
	Token string
	// Secrets are the values no file of a warm workspace may hold: the run's
	// token and those of the variables runner.yaml passes to steps.
	Secrets []string
	// User owns the build's workspace and home while its setup runs, and the
	// run's copy of them. Nil is the runner's own user. Once the setup ends,
	// the build's are the runner's.
	User *syscall.Credential
	// Setup runs setup, a run of one step, with root as its directory, in
	// the kind's own isolation and with none of the run's secrets. root holds
	// workspace/, with the clone, and home/. root itself stays the runner's.
	Setup func(ctx context.Context, root string, setup runnerv1.RunRequest) RunResult
}

// WarmStart is how a run whose request had Warm started.
type WarmStart struct {
	Outcome runnerv1.WarmOutcome
	// Key names the warm workspace.
	Key string
	// Branch and Commit are what its clone was built at, when it has one.
	Branch, Commit string
	// Took is how long a build for this run took.
	Took time.Duration
	// Reason says why a cold run started empty.
	Reason string
}

// Line is what a run shows of how it started, first in its first step's
// output, such as "Warm workspace 3f2a91c from main@1a2b3c4 (built in 2m10s)".
// It is empty for a run without Warm.
func (w WarmStart) Line() string {
	key := w.Key[:min(7, len(w.Key))]
	switch w.Outcome {
	case "":
		return ""
	case runnerv1.WarmCold:
		return fmt.Sprintf("No warm workspace %s: %s. The run starts empty.", key, w.Reason)
	}
	line := "Warm workspace " + key
	if w.Commit != "" {
		line += " from " + strings.TrimPrefix(w.Branch+"@", "@") + w.Commit[:min(7, len(w.Commit))]
	}
	if w.Outcome == runnerv1.WarmBuilt {
		return line + fmt.Sprintf(" (built in %s)", w.Took.Round(time.Second))
	}
	return line + " (kept from an earlier run)"
}

// warmMeta is what a warm workspace records of its build, for the runs that
// start from it.
type warmMeta struct {
	Branch string `json:"branch,omitempty"`
	Commit string `json:"commit,omitempty"`
}

// Start gives a run whose request has Warm the workspace and home its warm
// workspace left, in root's workspace/ and home/, which it makes and gives
// to build.User. It builds
// the warm workspace with build first when the store has none for the key.
// It never fails the run: a run whose warm workspace cannot be built or
// copied starts with both empty, and is cold. A nil store keeps none.
func (s *WarmStore) Start(ctx context.Context, request runnerv1.RunRequest, root string, build WarmBuild) WarmStart {
	warm := request.Warm
	if warm == nil {
		return WarmStart{}
	}
	start := WarmStart{Key: warm.Key}
	cold := func(reason string) WarmStart {
		start.Outcome, start.Reason = runnerv1.WarmCold, runnerv1.MaskSecrets(reason, build.Secrets...)
		return start
	}
	targets := []string{filepath.Join(root, "workspace"), filepath.Join(root, "home")}
	for _, target := range targets {
		if err := os.MkdirAll(target, 0o700); err != nil {
			return cold(err.Error())
		}
	}
	switch {
	case s == nil:
		return cold("this runner keeps no warm workspaces")
	case !runnerv1.ValidWarmKey(warm.Key):
		return cold("its key is not a SHA-256")
	}
	project := filepath.Join(s.directory, digest(request.Repository))
	if err := os.MkdirAll(project, 0o711); err != nil {
		return cold(err.Error())
	}
	entry := filepath.Join(project, warm.Key)
	outcome, meta, reason := s.copyReady(ctx, entry, targets)
	if outcome == "" {
		began := time.Now()
		outcome, meta, reason = s.buildOnce(ctx, request, project, entry, targets, build)
		start.Took = time.Since(began)
	}
	for _, target := range targets {
		if outcome != runnerv1.WarmCold {
			if err := Chown(target, build.User); err != nil {
				outcome, reason = runnerv1.WarmCold, err.Error()
			}
		}
	}
	if outcome == runnerv1.WarmCold {
		// The run starts empty, whatever a copy left.
		for _, target := range targets {
			_ = emptyDirectory(target)
		}
		return cold(reason)
	}
	start.Outcome, start.Branch, start.Commit = outcome, meta.Branch, meta.Commit
	return start
}

// copyReady copies the ready warm workspace at entry into targets. It
// returns no outcome when there is none.
func (s *WarmStore) copyReady(ctx context.Context, entry string, targets []string) (runnerv1.WarmOutcome, warmMeta, string) {
	held, err := lockDirectory(ctx, entry, syscall.LOCK_SH)
	if errors.Is(err, fs.ErrNotExist) {
		return "", warmMeta{}, ""
	}
	if err != nil {
		return runnerv1.WarmCold, warmMeta{}, err.Error()
	}
	defer held.Close()
	// A removal may have moved it aside while this run waited.
	if !stillNamed(held, entry) {
		return "", warmMeta{}, ""
	}
	var meta warmMeta
	body, err := os.ReadFile(filepath.Join(entry, warmMetaFile))
	if err == nil {
		err = json.Unmarshal(body, &meta)
	}
	if err != nil {
		return runnerv1.WarmCold, meta, fmt.Sprintf("read the warm workspace: %v", err)
	}
	for index, name := range []string{"workspace", "home"} {
		if err := copyTree(ctx, filepath.Join(entry, name), targets[index]); err != nil {
			return runnerv1.WarmCold, meta, fmt.Sprintf("copy the warm workspace: %v", err)
		}
	}
	return runnerv1.WarmHit, meta, ""
}

// buildOnce builds the warm workspace at entry under its project's lock and
// copies it into targets. A run that waited while another built the same key
// copies what that one built.
func (s *WarmStore) buildOnce(ctx context.Context, request runnerv1.RunRequest, project, entry string, targets []string, build WarmBuild) (runnerv1.WarmOutcome, warmMeta, string) {
	held, err := lockDirectory(ctx, project, syscall.LOCK_EX)
	if err != nil {
		return runnerv1.WarmCold, warmMeta{}, err.Error()
	}
	defer held.Close()
	if outcome, meta, reason := s.copyReady(ctx, entry, targets); outcome != "" {
		return outcome, meta, reason
	}
	if reason := s.build(ctx, request, project, entry, build); reason != "" {
		return runnerv1.WarmCold, warmMeta{}, reason
	}
	// One warm workspace per project: the key just built replaces the rest.
	others, _ := os.ReadDir(project)
	for _, other := range others {
		if path := filepath.Join(project, other.Name()); path != entry {
			removeWarm(path)
		}
	}
	outcome, meta, reason := s.copyReady(ctx, entry, targets)
	if outcome == runnerv1.WarmHit {
		outcome = runnerv1.WarmBuilt
	}
	return outcome, meta, reason
}

// build makes the warm workspace at entry: it clones the run's repository at
// Warm.Commit, runs the setup, checks what it left and renames it into place.
// It returns why it kept nothing, or "".
func (s *WarmStore) build(ctx context.Context, request runnerv1.RunRequest, project, entry string, build WarmBuild) string {
	temporary, err := os.MkdirTemp(project, warmBuildPrefix)
	if err != nil {
		return err.Error()
	}
	defer os.RemoveAll(temporary)
	if err := os.Chmod(temporary, 0o711); err != nil {
		return err.Error()
	}
	workspace, home := filepath.Join(temporary, "workspace"), filepath.Join(temporary, "home")
	for _, directory := range []string{workspace, home} {
		if err := os.Mkdir(directory, 0o700); err != nil {
			return err.Error()
		}
	}
	var meta warmMeta
	if request.Repository != "" {
		if meta, err = s.clone(ctx, request, workspace, build.Token); err != nil {
			return fmt.Sprintf("clone %s at %s: %v", request.Repository, request.Warm.Commit, err)
		}
	}
	for _, directory := range []string{workspace, home} {
		if err := Chown(directory, build.User); err != nil {
			return err.Error()
		}
	}
	setupID, err := randomID("run", 12)
	if err != nil {
		return err.Error()
	}
	result := build.Setup(ctx, temporary, runnerv1.RunRequest{
		RunID:         setupID,
		JobID:         request.JobID,
		Pipeline:      request.Pipeline,
		Prompt:        "Set up the warm workspace.",
		Steps:         []runnerv1.Step{{Name: "setup", Run: request.Warm.Run}},
		TimeoutMillis: request.TimeoutMillis,
		GitName:       request.GitName,
		GitEmail:      request.GitEmail,
	})
	if result.State != StateSucceeded {
		if failure, ok := strings.CutPrefix(result.Error, "step setup: "); ok {
			return "the setup " + failure
		}
		return "the setup could not run: " + result.Error
	}
	// The setup is over, so what it left is the runner's again, and the
	// runner's own git reads it.
	if build.User != nil {
		runner := &syscall.Credential{Uid: uint32(os.Getuid()), Gid: uint32(os.Getgid())}
		for _, directory := range []string{workspace, home} {
			if err := Chown(directory, runner); err != nil {
				return err.Error()
			}
		}
	}
	if reason := s.check(ctx, workspace, request.Repository != "", build.Secrets); reason != "" {
		return reason
	}
	if reason := s.check(ctx, home, false, build.Secrets); reason != "" {
		return reason
	}
	// Only workspace/ and home/ are kept: the rest is what the setup's run
	// needed, such as its control directory and event log.
	leftovers, err := os.ReadDir(temporary)
	if err != nil {
		return err.Error()
	}
	for _, leftover := range leftovers {
		if name := leftover.Name(); name != "workspace" && name != "home" {
			if err := os.RemoveAll(filepath.Join(temporary, name)); err != nil {
				return err.Error()
			}
		}
	}
	body, err := json.Marshal(meta)
	if err != nil {
		return err.Error()
	}
	if err := os.WriteFile(filepath.Join(temporary, warmMetaFile), body, 0o600); err != nil {
		return err.Error()
	}
	if err := os.Chmod(temporary, 0o700); err != nil {
		return err.Error()
	}
	if err := os.Rename(temporary, entry); err != nil {
		return err.Error()
	}
	return ""
}

// clone clones the run's repository into workspace with the run's token, as
// jidoka checkout does, and moves the default branch to Warm.Commit. It
// returns the branch and commit. origin stays the repository's own URL, so
// jidoka checkout knows the clone.
func (s *WarmStore) clone(ctx context.Context, request runnerv1.RunRequest, workspace, token string) (warmMeta, error) {
	commit := request.Warm.Commit
	if commit == "" || runnerv1.ValidateBaseSHA(commit) != nil {
		return warmMeta{}, fmt.Errorf("%q is not a commit SHA", commit)
	}
	repo, err := forge.ParseRepo(request.Repository)
	if err != nil {
		return warmMeta{}, err
	}
	credentials, err := forgeauth.StepEnvironment(token, repo, ForgeEndpoint(request, repo))
	if err != nil {
		return warmMeta{}, err
	}
	// The forge's credential helper, which reads the token from the
	// environment, follows the settings that turn every other program off.
	overrides := slices.Concat(staticGitOverrides, gitConfigOf(credentials), s.cloneConfig)
	git := workspaceGit{dir: workspace, env: workspaceGitEnv(append(slices.Clone(s.environment), credentials...), overrides)}
	if err := git.run(ctx, nil, "clone", "--quiet", "--no-checkout", "--", repo.CloneURL(), "."); err != nil {
		return warmMeta{}, err
	}
	if err := git.run(ctx, nil, "reset", "--quiet", "--hard", commit); err != nil {
		return warmMeta{}, err
	}
	branch, err := git.output(ctx, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return warmMeta{}, err
	}
	return warmMeta{Branch: branch, Commit: commit}, nil
}

// gitConfigOf is the git configuration an environment sets with
// GIT_CONFIG_COUNT, GIT_CONFIG_KEY_<n> and GIT_CONFIG_VALUE_<n>, in order.
func gitConfigOf(environment []string) [][2]string {
	values := map[string]string{}
	for _, entry := range environment {
		name, value, _ := strings.Cut(entry, "=")
		values[name] = value
	}
	count, _ := strconv.Atoi(values["GIT_CONFIG_COUNT"])
	config := make([][2]string, 0, count)
	for index := range count {
		config = append(config, [2]string{values[fmt.Sprintf("GIT_CONFIG_KEY_%d", index)], values[fmt.Sprintf("GIT_CONFIG_VALUE_%d", index)]})
	}
	return config
}

// check says why the runner will not keep what the setup left in directory,
// or "". In a clone, git must see nothing to commit, so the setup's output
// never lands in a commit. No file may hold a secret.
func (s *WarmStore) check(ctx context.Context, directory string, cloned bool, secrets []string) string {
	if cloned {
		git := openWorkspaceGit(ctx, Workspace{Directory: directory, Environment: s.environment})
		// The flags win over any setting the setup left in .git.
		status, err := git.output(ctx, "status", "--porcelain", "--untracked-files=all", "--ignore-submodules=none")
		if err != nil {
			return fmt.Sprintf("git status after the setup: %v", err)
		}
		if status != "" {
			lines := strings.Split(status, "\n")
			return fmt.Sprintf("the setup left changes git does not ignore, such as %s. Add what it makes to .gitignore", strings.TrimSpace(lines[0][min(2, len(lines[0])):]))
		}
	}
	holder, err := holdsSecret(directory, secrets)
	if err != nil {
		return fmt.Sprintf("look for secrets after the setup: %v", err)
	}
	if holder != "" {
		return fmt.Sprintf("the setup left a secret of the run in %s", holder)
	}
	return ""
}

// holdsSecret returns the first regular file under directory that holds one
// of secrets, as a path from directory, or "".
func holdsSecret(directory string, secrets []string) (string, error) {
	var values [][]byte
	longest := 0
	for _, secret := range secrets {
		if len(secret) >= minWarmSecret {
			values = append(values, []byte(secret))
			longest = max(longest, len(secret))
		}
	}
	if len(values) == 0 {
		return "", nil
	}
	var found string
	buffer := make([]byte, 1<<20+longest)
	err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		holds, err := fileHolds(path, values, buffer, longest)
		if err != nil {
			return err
		}
		if holds {
			found, _ = filepath.Rel(directory, path)
			return fs.SkipAll
		}
		return nil
	})
	return found, err
}

// fileHolds reports whether the regular file at path holds one of values,
// reading it through buffer, which holds longest bytes more than one read.
func fileHolds(path string, values [][]byte, buffer []byte, longest int) (bool, error) {
	// A FIFO left in place of the file never blocks the open.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return false, err
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return false, err
	}
	kept := 0
	for {
		read, err := file.Read(buffer[kept : len(buffer)-longest+kept])
		window := buffer[:kept+read]
		for _, value := range values {
			if bytes.Contains(window, value) {
				return true, nil
			}
		}
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		// A value split across two reads is whole in the next window.
		kept = min(longest-1, len(window))
		copy(buffer, window[len(window)-kept:])
	}
}

// sweep removes what no run can use: in this scope, the builds and removals
// a stopped runner left, and every other scope whole. It skips what a live
// runner holds, for a later sweep.
func (s *WarmStore) sweep() {
	scopes, _ := os.ReadDir(s.root)
	for _, scope := range scopes {
		scopeDirectory := filepath.Join(s.root, scope.Name())
		ours := scopeDirectory == s.directory
		projects, _ := os.ReadDir(scopeDirectory)
		for _, project := range projects {
			projectDirectory := filepath.Join(scopeDirectory, project.Name())
			held, ok := tryLockDirectory(projectDirectory, syscall.LOCK_EX)
			if !ok {
				continue
			}
			entries, _ := os.ReadDir(projectDirectory)
			for _, entry := range entries {
				name := entry.Name()
				switch {
				case strings.HasPrefix(name, warmBuildPrefix), strings.HasPrefix(name, warmTrashPrefix):
					_ = os.RemoveAll(filepath.Join(projectDirectory, name))
				case !ours:
					removeWarm(filepath.Join(projectDirectory, name))
				}
			}
			_ = held.Close()
			if !ours {
				_ = os.Remove(projectDirectory)
			}
		}
		if !ours {
			_ = os.Remove(scopeDirectory)
		}
	}
}

// removeWarm removes the warm workspace at path unless a run is copying it.
// It moves it aside first, so no run ever finds half of it.
func removeWarm(path string) {
	held, ok := tryLockDirectory(path, syscall.LOCK_EX)
	if !ok {
		return
	}
	defer held.Close()
	suffix, err := randomID("old", 8)
	if err != nil {
		return
	}
	trash := filepath.Join(filepath.Dir(path), warmTrashPrefix+suffix)
	if os.Rename(path, trash) == nil {
		_ = os.RemoveAll(trash)
	}
}

// lockDirectory opens directory and flocks it, waiting while ctx lasts. Each
// open file has a lock of its own, so it excludes the runs of this runner
// and of any other runner on the same data directory alike.
func lockDirectory(ctx context.Context, directory string, how int) (*os.File, error) {
	for {
		held, ok, err := lockNow(directory, how)
		if ok || err != nil {
			return held, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(warmLockPoll):
		}
	}
}

// tryLockDirectory flocks directory if no one holds a lock that excludes it.
func tryLockDirectory(directory string, how int) (*os.File, bool) {
	held, ok, _ := lockNow(directory, how)
	return held, ok
}

func lockNow(directory string, how int) (*os.File, bool, error) {
	file, err := os.Open(directory)
	if err != nil {
		return nil, false, err
	}
	err = syscall.Flock(int(file.Fd()), how|syscall.LOCK_NB)
	if err == nil {
		return file, true, nil
	}
	_ = file.Close()
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, false, nil
	}
	return nil, false, err
}

// stillNamed reports whether path still names the directory held is open on.
func stillNamed(held *os.File, path string) bool {
	opened, err := held.Stat()
	if err != nil {
		return false
	}
	named, err := os.Lstat(path)
	return err == nil && os.SameFile(opened, named)
}

// copyTree copies what from holds into to, keeping links as links and each
// file's mode and times. Each file is a clone where the file system can make
// one: cp -c on macOS and cp --reflink=auto on Linux.
func copyTree(ctx context.Context, from, to string) error {
	args := []string{"-pPR", from + "/.", to}
	switch runtime.GOOS {
	case "darwin":
		args = append([]string{"-c"}, args...)
	case "linux":
		args = append([]string{"--reflink=auto"}, args...)
	}
	output, err := exec.CommandContext(ctx, "cp", args...).CombinedOutput()
	if err != nil {
		if detail := strings.TrimSpace(string(output)); detail != "" {
			return errors.New(detail)
		}
		return err
	}
	return nil
}

// emptyDirectory removes everything in directory, and keeps it.
func emptyDirectory(directory string) error {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(directory, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

// digest names a directory after text, which may hold any character.
func digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:16])
}
