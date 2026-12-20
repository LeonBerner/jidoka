package runner

import (
	"context"
	"sync"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

type KeptWarm[T any] struct {
	Find  func(ctx context.Context) (T, WarmMeta, bool, error)
	Build func(ctx context.Context) (T, WarmMeta, error)
}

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
		// Another run can build the key while this one waits.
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

type WarmBuilds struct {
	mu     sync.Mutex
	places map[string]chan struct{}
}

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
