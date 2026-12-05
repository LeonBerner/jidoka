package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/tickets"
)

// snapshotVersion is the layout of an encoded snapshot. Raise it when a
// snapshot written by this version could not be read by the one before.
const snapshotVersion = 1

// maxCachedConfigs bounds how many older configs an engine keeps parsed. The
// database holds the rest.
const maxCachedConfigs = 8

// runConfig is an immutable snapshot of what shapes a run: the factory and the
// run settings. A run keeps the one that was current when it was queued, so a
// reload, a restart or another replica never changes it. Forges are not part
// of it. They are credentials and clients, and every run uses the live ones.
type runConfig struct {
	factory    *factory.Factory
	runTimeout time.Duration
	handle     string
	autoMerge  bool
	// hash is the content address of body, empty for a config with no factory
	// sources to snapshot.
	hash string
	// body is the encoded snapshot that hash names.
	body []byte
}

func (c *runConfig) builtFrom(o Options) bool {
	return c.factory == o.Factory && c.runTimeout == o.RunTimeout && c.handle == o.Handle && c.autoMerge == o.AutoMerge
}

// snapshot is the stored form of a runConfig. Its Files are the factory's
// sources: agents, prompts, scripts, pipelines and automations.
type snapshot struct {
	Version    int               `json:"version"`
	Files      map[string]string `json:"files"`
	RunTimeout time.Duration     `json:"run_timeout"`
	Handle     string            `json:"handle"`
	AutoMerge  bool              `json:"auto_merge"`
}

// newRunConfig makes the config for a factory and its settings. A factory that
// did not come from Load or FromSources has no sources, and so no snapshot.
func newRunConfig(loaded *factory.Factory, runTimeout time.Duration, handle string, autoMerge bool) *runConfig {
	cfg := &runConfig{factory: loaded, runTimeout: runTimeout, handle: handle, autoMerge: autoMerge}
	if loaded == nil || len(loaded.Sources) == 0 {
		return cfg
	}
	// Marshal sorts map keys, so equal configs encode to equal bytes.
	cfg.body, _ = json.Marshal(snapshot{
		Version:    snapshotVersion,
		Files:      loaded.Sources,
		RunTimeout: runTimeout,
		Handle:     handle,
		AutoMerge:  autoMerge,
	})
	sum := sha256.Sum256(cfg.body)
	cfg.hash = hex.EncodeToString(sum[:])
	return cfg
}

// decodeSnapshot rebuilds the config a stored body encodes, after checking
// that it is the one hash names.
func decodeSnapshot(hash string, body []byte) (*runConfig, error) {
	if sum := sha256.Sum256(body); hex.EncodeToString(sum[:]) != hash {
		return nil, errors.New("does not match its hash")
	}
	var stored snapshot
	if err := json.Unmarshal(body, &stored); err != nil {
		return nil, err
	}
	if stored.Version != snapshotVersion {
		return nil, fmt.Errorf("is version %d, and this engine reads version %d", stored.Version, snapshotVersion)
	}
	loaded, err := factory.FromSources(stored.Files)
	if err != nil {
		return nil, err
	}
	return &runConfig{factory: loaded, runTimeout: stored.RunTimeout, handle: stored.Handle, autoMerge: stored.AutoMerge, hash: hash, body: body}, nil
}

// configCache holds recently used configs by hash. It is derived from the
// database, so losing an entry costs a read and nothing else. The engine's
// mutex guards it.
type configCache struct {
	byHash map[string]*runConfig
	order  []string
}

func (c *configCache) get(hash string) *runConfig { return c.byHash[hash] }

func (c *configCache) put(cfg *runConfig) {
	if cfg == nil || cfg.hash == "" || c.byHash[cfg.hash] != nil {
		return
	}
	if c.byHash == nil {
		c.byHash = map[string]*runConfig{}
	}
	if len(c.order) >= maxCachedConfigs {
		delete(c.byHash, c.order[0])
		c.order = c.order[1:]
	}
	c.byHash[cfg.hash] = cfg
	c.order = append(c.order, cfg.hash)
}

// currentConfig is the config new runs are queued with. When the factory or a
// run setting has changed since it was built, it builds the new one and keeps
// the old one in the cache, for the runs queued with it.
func (e *Engine) currentConfig() *runConfig {
	e.mu.RLock()
	cfg := e.current
	fresh := cfg != nil && cfg.builtFrom(e.Options)
	e.mu.RUnlock()
	if fresh {
		return cfg
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.current == nil || !e.current.builtFrom(e.Options) {
		e.configs.put(e.current)
		e.current = newRunConfig(e.Factory, e.RunTimeout, e.Handle, e.AutoMerge)
	}
	return e.current
}

// persist saves cfg's snapshot, once per engine, before the first run that
// uses it is queued. Saving is idempotent, so replicas may save the same one.
func (e *Engine) persist(ctx context.Context, cfg *runConfig) error {
	if cfg.hash == "" {
		return nil
	}
	e.mu.RLock()
	saved := e.persisted == cfg.hash
	e.mu.RUnlock()
	if saved {
		return nil
	}
	if err := e.Store.SaveFactorySnapshot(ctx, cfg.hash, cfg.body); err != nil {
		return fmt.Errorf("save factory snapshot: %w", err)
	}
	e.mu.Lock()
	e.persisted = cfg.hash
	e.mu.Unlock()
	return nil
}

// resolveConfig is the config run was queued with. When that cannot be had, it
// is the current config, and the error says why.
func (e *Engine) resolveConfig(ctx context.Context, run tickets.Run) (*runConfig, error) {
	current := e.currentConfig()
	e.mu.RLock()
	cached := e.configs.get(run.FactorySnapshot)
	e.mu.RUnlock()
	switch {
	case run.FactorySnapshot == current.hash:
		return current, nil
	case run.FactorySnapshot == "":
		return current, errors.New("it was queued before factory snapshots")
	case cached != nil:
		return cached, nil
	}
	body, err := e.Store.FactorySnapshot(ctx, run.FactorySnapshot)
	if err != nil {
		return current, fmt.Errorf("its factory snapshot is unavailable: %w", err)
	}
	cfg, err := decodeSnapshot(run.FactorySnapshot, body)
	if err != nil {
		return current, fmt.Errorf("its factory snapshot is unreadable: %w", err)
	}
	e.mu.Lock()
	e.configs.put(cfg)
	e.mu.Unlock()
	return cfg, nil
}

// configForRun is resolveConfig, logging when it had to use the current config.
func (e *Engine) configForRun(ctx context.Context, run tickets.Run) *runConfig {
	cfg, err := e.resolveConfig(ctx, run)
	if err != nil {
		fmt.Fprintf(e.Log, "jidoka: run %s uses the current factory: %v\n", run.ID, err)
	}
	return cfg
}

// FactoryForRun is the factory run was queued with, or the current one when
// that is unavailable.
func (e *Engine) FactoryForRun(ctx context.Context, run tickets.Run) *factory.Factory {
	cfg, _ := e.resolveConfig(ctx, run)
	return cfg.factory
}

// PruneSnapshots deletes the stored snapshots that no queued or running run
// uses and that are not the current one. It returns how many it deleted.
func (e *Engine) PruneSnapshots(ctx context.Context) (int64, error) {
	return e.Store.PruneFactorySnapshots(ctx, e.currentConfig().hash)
}
