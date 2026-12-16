package runner

import (
	"context"
	"sync"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// KeptWarm is how a runner keeps warm workspaces somewhere other than its own
// disk, such as a snapshot or an image a T names.
type KeptWarm[T any] struct {
	// Find returns the warm workspace for the run's key, and false when the
	// runner keeps none.
	Find func(ctx context.Context) (T, WarmMeta, bool, error)
	// Build builds it and keeps it.
	Build func(ctx context.Context) (T, WarmMeta, error)
}

// StartKept finds the warm workspace a run with Warm starts from, and builds
// it first when the runner keeps none for the key. Runs of one repository
// build in turn, so two that need a key build it once. It never fails the
// run: without a warm workspace the run is cold and T is empty. Nil builds
// means the runner keeps none. No reason shows one of secrets.
func StartKept[T any](ctx context.Context, builds *WarmBuilds, request runnerv1.RunRequest, secrets []string, kept KeptWarm[T]) (WarmStart, T) {
	var none T
	if request.Warm == nil {
		return WarmStart{}, none
	}
	start := WarmStart{Key: request.Warm.Key}
	switch {
	case builds == nil:
		return start.Cold("this runner keeps no warm workspaces"), none
	case !runnerv1.ValidWarmKey(start.Key):
		return start.Cold("its key is not a SHA-256"), none
	}
	found, meta, ok, err := kept.Find(ctx)
	if err == nil && !ok {
		began := time.Now()
		var unlock func()
		if unlock, err = builds.lock(ctx, request.Repository); err != nil {
			return start.Cold(err.Error(), secrets...), none
		}
		defer unlock()
		// Another run may have built the key while this one waited.
		if found, meta, ok, err = kept.Find(ctx); err == nil && !ok {
			if found, meta, err = kept.Build(ctx); err == nil {
				start.Outcome, start.Took = runnerv1.WarmBuilt, time.Since(began)
			}
		}
	}
	if err != nil {
		return start.Cold(err.Error(), secrets...), none
	}
	if start.Outcome == "" {
		start.Outcome = runnerv1.WarmHit
	}
	start.Branch, start.Commit = meta.Branch, meta.Commit
	return start, found
}

// WarmBuilds lets one run at a time build a repository's warm workspace.
type WarmBuilds struct {
	mu     sync.Mutex
	places map[string]chan struct{}
}

// lock waits for the repository's only place to build, while ctx lasts.
func (b *WarmBuilds) lock(ctx context.Context, repository string) (unlock func(), err error) {
	b.mu.Lock()
	if b.places == nil {
		b.places = map[string]chan struct{}{}
	}
	place := b.places[repository]
	if place == nil {
		place = make(chan struct{}, 1)
		b.places[repository] = place
	}
	b.mu.Unlock()
	select {
	case place <- struct{}{}:
		return func() { <-place }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
