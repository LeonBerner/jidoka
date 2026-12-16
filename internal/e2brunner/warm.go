package e2brunner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runner"
)

const (
	// warmFile is what a sandbox's warm workspace records of its clone, in
	// Directory.
	warmFile = "warm.json"
	// warmIndexFile lists the runner's warm workspaces in its data directory.
	warmIndexFile = "e2b-warm.json"
	// snapshotTimeout bounds the call that takes a snapshot, which answers
	// once E2B has stored the sandbox's disk.
	snapshotTimeout = 10 * time.Minute
)

// WarmSnapshots are a runner's warm workspaces on E2B: one filesystem-only
// snapshot for each project, of a sandbox its setup ran in. A run's sandbox
// is created from the snapshot, so it starts with a copy of its own, and
// nothing a run does changes the snapshot.
//
// E2B keeps a snapshot until someone deletes it. One that a new key replaced
// is deleted once no run started from it is going, and SweepOrphans deletes
// what a stopped runner left.
type WarmSnapshots struct {
	path     string
	template string

	mu sync.Mutex
	// kept is the warm workspace of each project, by repository.
	kept map[string]warmSnapshot
	// building holds a project's only place to build, so two runs build a
	// key once.
	building map[string]chan struct{}
	// runs counts the runs going from each snapshot, by ID.
	runs map[string]int
	// retired are the snapshots to delete once no run goes from them.
	retired map[string]bool
}

// warmSnapshot is one project's warm workspace.
type warmSnapshot struct {
	// Template is what the setup's sandbox was created from, so that a
	// runner with a new template builds again.
	Template string `json:"template"`
	Key      string `json:"key"`
	Snapshot string `json:"snapshot"`
	runner.WarmMeta
}

// OpenWarmSnapshots reads which warm workspaces the runner of dataDirectory
// keeps. An index it cannot read is an empty one: the next runs build again,
// and SweepOrphans deletes the snapshots it named.
func OpenWarmSnapshots(dataDirectory, template string) (*WarmSnapshots, error) {
	if err := os.MkdirAll(dataDirectory, 0o700); err != nil {
		return nil, fmt.Errorf("warm workspaces: %w", err)
	}
	warm := &WarmSnapshots{
		path: filepath.Join(dataDirectory, warmIndexFile), template: template,
		building: map[string]chan struct{}{}, runs: map[string]int{}, retired: map[string]bool{},
	}
	body, err := os.ReadFile(warm.path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("warm workspaces: %w", err)
	}
	if json.Unmarshal(body, &warm.kept) != nil || warm.kept == nil {
		warm.kept = map[string]warmSnapshot{}
	}
	return warm, nil
}

// take returns the project's snapshot for key and counts a run from it, which
// release ends.
func (w *WarmSnapshots) take(project, key string) (warmSnapshot, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	kept, ok := w.kept[project]
	if !ok || kept.Key != key || kept.Template != w.template {
		return warmSnapshot{}, false
	}
	w.runs[kept.Snapshot]++
	return kept, true
}

// release ends a run from snapshot, and reports whether to delete it now.
func (w *WarmSnapshots) release(snapshot string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.runs[snapshot]--; w.runs[snapshot] > 0 {
		return false
	}
	delete(w.runs, snapshot)
	due := w.retired[snapshot]
	delete(w.retired, snapshot)
	return due
}

// keep makes built the project's warm workspace. It returns the snapshot it
// replaced when that is to delete now, or "".
func (w *WarmSnapshots) keep(project string, built warmSnapshot) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	replaced := w.kept[project].Snapshot
	w.kept[project] = built
	return w.retire(replaced)
}

// forget drops the project's warm workspace if it is still snapshot, so the
// next run builds again.
func (w *WarmSnapshots) forget(project, snapshot string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.kept[project].Snapshot == snapshot {
		delete(w.kept, project)
		w.retire(snapshot)
	}
}

// retire saves the index, which no longer names snapshot, and returns
// snapshot when no run goes from it. Otherwise the last release returns it.
// An index that cannot be saved costs a build after the next start, when
// SweepOrphans deletes the snapshots it does not name. w.mu is held.
func (w *WarmSnapshots) retire(snapshot string) string {
	if body, err := json.Marshal(w.kept); err == nil {
		temporary := w.path + ".tmp"
		if os.WriteFile(temporary, body, 0o600) == nil {
			_ = os.Rename(temporary, w.path)
		}
	}
	if snapshot != "" && w.runs[snapshot] > 0 {
		w.retired[snapshot] = true
		return ""
	}
	return snapshot
}

// holds reports whether snapshot is a project's warm workspace, or one that
// a run still goes from.
func (w *WarmSnapshots) holds(snapshot string) bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, kept := range w.kept {
		if kept.Snapshot == snapshot {
			return true
		}
	}
	return w.runs[snapshot] > 0
}

// lock waits for the project's only place to build, while ctx lasts.
func (w *WarmSnapshots) lock(ctx context.Context, project string) (unlock func(), err error) {
	w.mu.Lock()
	place := w.building[project]
	if place == nil {
		place = make(chan struct{}, 1)
		w.building[project] = place
	}
	w.mu.Unlock()
	select {
	case place <- struct{}{}:
		return func() { <-place }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// warmStart is how a run starts: what it says of its warm workspace, and the
// snapshot its sandbox is created from, or "" for the template.
type warmStart struct {
	runner.WarmStart
	snapshot string
	secrets  []string
}

// cold makes the run start from the template, and says why.
func (s *warmStart) cold(reason string) {
	s.WarmStart = runner.WarmStart{Key: s.Key, Outcome: runnerv1.WarmCold, Reason: runnerv1.MaskSecrets(reason, s.secrets...)}
	s.snapshot = ""
}

// startWarm finds the snapshot a run with Warm starts from, and builds it
// first when the runner keeps none for the key. It never fails the run: one
// whose warm workspace cannot be built starts from the template, cold. The
// caller releases the snapshot once the run ends.
func (c Connector) startWarm(ctx context.Context, request runnerv1.RunRequest, token string, timeout time.Duration) warmStart {
	if request.Warm == nil {
		return warmStart{}
	}
	start := warmStart{WarmStart: runner.WarmStart{Key: request.Warm.Key}, secrets: []string{token}}
	switch {
	case c.Warm == nil:
		start.cold("this runner keeps no warm workspaces")
		return start
	case !runnerv1.ValidWarmKey(request.Warm.Key):
		start.cold("its key is not a SHA-256")
		return start
	}
	use := func(kept warmSnapshot, outcome runnerv1.WarmOutcome) warmStart {
		start.Outcome, start.Branch, start.Commit, start.snapshot = outcome, kept.Branch, kept.Commit, kept.Snapshot
		return start
	}
	if kept, ok := c.Warm.take(request.Repository, request.Warm.Key); ok {
		return use(kept, runnerv1.WarmHit)
	}
	began := time.Now()
	unlock, err := c.Warm.lock(ctx, request.Repository)
	if err != nil {
		start.cold(err.Error())
		return start
	}
	defer unlock()
	// Another run may have built the key while this one waited.
	if kept, ok := c.Warm.take(request.Repository, request.Warm.Key); ok {
		return use(kept, runnerv1.WarmHit)
	}
	built, err := c.buildWarm(ctx, request, token, timeout)
	if err != nil {
		start.cold(err.Error())
		return start
	}
	if replaced := c.Warm.keep(request.Repository, built); replaced != "" {
		c.deleteSnapshot(replaced)
	}
	kept, _ := c.Warm.take(request.Repository, request.Warm.Key)
	start.Took = time.Since(began)
	return use(kept, runnerv1.WarmBuilt)
}

// buildWarm runs the setup in a sandbox of its own, created and networked as
// a run's is, and takes a snapshot of it. One process clones with the run's
// token and ends, and the next runs the setup without it. Nothing of env
// enters the sandbox. The snapshot holds the disk alone: one of the memory
// could hold the token, and what the setup left running.
func (c Connector) buildWarm(ctx context.Context, request runnerv1.RunRequest, token string, timeout time.Duration) (warmSnapshot, error) {
	setup, err := runner.WarmSetup(request)
	if err != nil {
		return warmSnapshot{}, err
	}
	lifetime := timeout + setupAllowance
	ctx, cancel := context.WithTimeout(ctx, lifetime)
	defer cancel()
	created, err := c.create(ctx, c.Config.Template, setup.RunID, lifetime)
	if err != nil {
		_ = c.killRun(setup.RunID)
		return warmSnapshot{}, fmt.Errorf("create an E2B sandbox for the setup: %w", err)
	}
	// A sandbox this cannot kill ends at its own E2B timeout.
	defer func() { _ = c.kill(created.ID) }()
	// The spool of a build is no run's, so nothing reads it.
	spool, err := os.MkdirTemp("", "jidoka-warm-")
	if err != nil {
		return warmSnapshot{}, err
	}
	defer os.RemoveAll(spool)
	half := func(process string, request runnerv1.RunRequest, environment map[string]string) error {
		run := &sandboxRun{envd: envd{url: c.Config.SandboxURL, sandbox: created}, process: process, request: request, lifetime: lifetime}
		if result := run.execute(ctx, environment, spool); result.State != runner.StateSucceeded {
			return errors.New(result.Error)
		}
		return nil
	}
	built := warmSnapshot{Template: c.Warm.template, Key: request.Warm.Key}
	if request.Repository != "" {
		clone := runnerv1.RunRequest{RunID: setup.RunID, Repository: request.Repository, ForgeKind: request.ForgeKind, ForgeAPIURL: request.ForgeAPIURL, Warm: request.Warm}
		environment := gitEnvironment()
		environment["GH_TOKEN"] = token
		if err := half(cloneProcess, clone, environment); err != nil {
			return warmSnapshot{}, err
		}
	}
	if err := half(setupProcess, setup, gitEnvironment()); err != nil {
		return warmSnapshot{}, err
	}
	if request.Repository != "" {
		body, err := envd{url: c.Config.SandboxURL, sandbox: created}.download(ctx, Directory+"/"+warmFile, 4<<10)
		if err == nil {
			err = json.Unmarshal(body, &built.WarmMeta)
		}
		if err != nil {
			return warmSnapshot{}, fmt.Errorf("read what the setup's clone is of: %w", err)
		}
	}
	name, err := c.snapshotName()
	if err != nil {
		return warmSnapshot{}, err
	}
	if built.Snapshot, err = c.api().snapshot(ctx, created.ID, name); err != nil {
		return warmSnapshot{}, fmt.Errorf("take a snapshot of the E2B sandbox: %w", err)
	}
	return built, nil
}

// snapshotPrefix starts the name of each of this runner's snapshots, and of
// no other runner's, so a sweep finds them.
func (c Connector) snapshotPrefix() string { return "jidoka-warm-" + c.RunnerID + "-" }

func (c Connector) snapshotName() (string, error) {
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	return c.snapshotPrefix() + hex.EncodeToString(random), nil
}

// releaseWarm ends a run's use of the snapshot it started from.
func (c Connector) releaseWarm(snapshot string) {
	if c.Warm.release(snapshot) {
		c.deleteSnapshot(snapshot)
	}
}

// deleteSnapshot deletes a snapshot no run needs. One it cannot delete is
// SweepOrphans' to delete at the runner's next start.
func (c Connector) deleteSnapshot(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	_ = c.api().deleteSnapshot(ctx, id)
}

// unusableSnapshot reports whether err, from a create, says that E2B cannot
// make a sandbox from the snapshot, rather than that it made none this time.
func unusableSnapshot(err error) bool {
	var failed *statusError
	return errors.As(err, &failed) && (failed.status == 400 || failed.status == 404 || failed.status == 500)
}

// sweepSnapshots deletes this runner's snapshots that its index does not
// name. A runner that keeps no warm workspaces deletes them all.
func (c Connector) sweepSnapshots(ctx context.Context, log io.Writer) error {
	listed, err := c.api().snapshots(ctx)
	if err != nil {
		return fmt.Errorf("list E2B snapshots: %w", err)
	}
	var errs []error
	for _, each := range listed {
		if !each.named(c.snapshotPrefix()) || c.Warm.holds(each.ID) {
			continue
		}
		if err := c.api().deleteSnapshot(ctx, each.ID); err != nil {
			errs = append(errs, fmt.Errorf("delete E2B snapshot %s: %w", each.ID, err))
			continue
		}
		fmt.Fprintf(log, "jidoka: deleted unused E2B snapshot %s\n", each.ID)
	}
	return errors.Join(errs...)
}

// named reports whether a name of the snapshot starts with prefix. E2B gives
// a name as team/name:tag.
func (s snapshot) named(prefix string) bool {
	for _, name := range s.Names {
		if strings.HasPrefix(name[strings.LastIndex(name, "/")+1:], prefix) {
			return true
		}
	}
	return false
}
