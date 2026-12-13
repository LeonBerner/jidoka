package engine

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/forge"
)

// setupPath is where a repository keeps its setup. Jidoka reads it only at
// the tip of the default branch, so no job's branch chooses the setup its
// run starts from.
const setupPath = ".jidoka/setup.yaml"

// warmReadTimeout bounds the forge reads that give a run its Warm.
const warmReadTimeout = 5 * time.Second

// maxKeyFiles is the most files a setup's key may list.
const maxKeyFiles = 32

// setup is a repository's .jidoka/setup.yaml.
type setup struct {
	// run is the shell script that builds the warm workspace.
	run string
	// key lists the files, by path in the repository, whose content decides
	// when the warm workspace is stale.
	key []string
}

// parseSetup reads a setup file. It refuses a key it does not know, an empty
// run, and a key path that is not a clean path inside the repository.
func parseSetup(body []byte) (setup, error) {
	var file struct {
		Run string   `yaml:"run"`
		Key []string `yaml:"key"`
	}
	if err := config.DecodeStrict(setupPath, body, &file); err != nil {
		return setup{}, err
	}
	if strings.TrimSpace(file.Run) == "" {
		return setup{}, errors.New("run is empty")
	}
	if len(file.Key) > maxKeyFiles {
		return setup{}, fmt.Errorf("key lists %d files, more than %d", len(file.Key), maxKeyFiles)
	}
	for _, path := range file.Key {
		if path == "." || !fs.ValidPath(path) {
			return setup{}, fmt.Errorf("key lists %q, which is not a path inside the repository such as go.sum", path)
		}
	}
	return setup{run: file.Run, key: file.Key}, nil
}

// warmKey names the warm workspace a setup builds: the hex SHA-256 of the
// repository, the setup file and each key file's path and blob ID, by path.
// A key file the commit lacks has an empty blob ID, so adding it changes the
// key. Each part goes in after its length, so no two inputs hash the same
// bytes.
func warmKey(repo forge.RepoRef, file []byte, key []string, blobs map[string]string) string {
	hash := sha256.New()
	write := func(part string) {
		hash.Write(binary.BigEndian.AppendUint64(nil, uint64(len(part))))
		hash.Write([]byte(part))
	}
	write(repo.String())
	write(string(file))
	for _, path := range slices.Compact(slices.Sorted(slices.Values(key))) {
		write(path)
		write(blobs[path])
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// warmReads remembers the Warm each repository's setup gave at the last tip
// of its default branch read, since what a commit holds never changes.
type warmReads struct {
	mu   sync.Mutex
	tips map[string]warmTip
}

// warmTip is the Warm a setup gives at one commit, or nil for a setup that
// does not parse.
type warmTip struct {
	commit string
	warm   *runnerv1.Warm
}

// at is the Warm repo's setup gave at commit, if it was read there.
func (r *warmReads) at(repo forge.RepoRef, commit string) (*runnerv1.Warm, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	tip, ok := r.tips[repo.String()]
	if !ok || tip.commit != commit {
		return nil, false
	}
	if tip.warm == nil {
		return nil, true
	}
	warm := *tip.warm
	return &warm, true
}

func (r *warmReads) remember(repo forge.RepoRef, commit string, warm *runnerv1.Warm) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tips == nil {
		r.tips = map[string]warmTip{}
	}
	r.tips[repo.String()] = warmTip{commit: commit, warm: warm}
}

// warmFor is the Warm a run of repo starts from on a runner that keeps warm
// workspaces: its project's setup at the tip of the default branch. It is nil
// for a repository with no setup, and when the read fails, takes longer than
// warmTimeout or finds a setup that does not parse, which is logged. A run
// never waits for a warm workspace, and is never refused for one.
func (e *Engine) warmFor(ctx context.Context, runID, repo string) *runnerv1.Warm {
	forges := e.forges()
	if forges == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, e.warmTimeout)
	defer cancel()
	warm, err := e.readWarm(ctx, forges, repo)
	if err != nil {
		fmt.Fprintf(e.Log, "jidoka: run %s starts without a warm workspace: %v\n", runID, err)
	}
	return warm
}

func (e *Engine) readWarm(ctx context.Context, forges forge.Forges, repo string) (*runnerv1.Warm, error) {
	host, ref, err := forges.Resolve(repo)
	if err != nil {
		return nil, err
	}
	access, err := host.Access(ctx, ref)
	if err != nil {
		return nil, fmt.Errorf("read the default branch of %s: %w", ref, err)
	}
	commit, blobs, err := host.Blobs(ctx, ref, access.DefaultBranch, []string{setupPath})
	if err != nil {
		return nil, fmt.Errorf("look for %s on %s: %w", setupPath, access.DefaultBranch, err)
	}
	if _, ok := blobs[setupPath]; !ok {
		return nil, nil
	}
	if warm, ok := e.warm.at(ref, commit); ok {
		return warm, nil
	}
	file, err := host.File(ctx, ref, commit, setupPath)
	if err != nil {
		return nil, fmt.Errorf("read %s at %s: %w", setupPath, commit, err)
	}
	parsed, err := parseSetup(file)
	if err != nil {
		e.warm.remember(ref, commit, nil)
		return nil, fmt.Errorf("%s at %s: %w", setupPath, commit, err)
	}
	keyBlobs := map[string]string{}
	if len(parsed.key) > 0 {
		if _, keyBlobs, err = host.Blobs(ctx, ref, commit, parsed.key); err != nil {
			return nil, fmt.Errorf("read the key files of %s at %s: %w", setupPath, commit, err)
		}
	}
	warm := &runnerv1.Warm{Key: warmKey(ref, file, parsed.key, keyBlobs), Commit: commit, Run: parsed.run}
	e.warm.remember(ref, commit, warm)
	return warm, nil
}

// logWarm says how a run whose request had Warm started.
func (e *Engine) logWarm(runID string, outcome runnerv1.WarmOutcome) {
	how, ok := map[runnerv1.WarmOutcome]string{
		runnerv1.WarmHit:   "from a warm workspace its runner kept",
		runnerv1.WarmBuilt: "from a warm workspace its runner built for it",
		runnerv1.WarmCold:  "empty, since its runner could not build a warm workspace",
	}[outcome]
	if !ok {
		how = fmt.Sprintf("with a warm workspace its runner calls %q", outcome)
	}
	fmt.Fprintf(e.Log, "jidoka: run %s started %s\n", runID, how)
}
