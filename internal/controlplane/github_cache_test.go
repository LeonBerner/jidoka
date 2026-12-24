package controlplane

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestGitHubSemBypassedOnCacheHitAndRespectsContext(t *testing.T) {
	f := newFixture(t)
	key := repoLookup(installedLookup, "owner/repo")
	_, _, gen := f.server.githubCache.get(key, f.server.now())
	f.server.githubCache.set(key, true, f.server.now().Add(githubCacheTTL), gen)

	for range cap(f.server.githubSem) {
		f.server.githubSem <- struct{}{}
	}
	defer func() {
		for range cap(f.server.githubSem) {
			<-f.server.githubSem
		}
	}()

	if err := f.server.appInstalled(t.Context(), nil, "owner/repo", false); err != nil {
		t.Fatalf("cached appInstalled blocked or failed: %v", err)
	}

	// A refresh skips the cache, so it waits on githubSem until ctx ends.
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel()
	if err := f.server.appInstalled(ctx, nil, "owner/repo", true); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("uncached appInstalled = %v, want context.DeadlineExceeded", err)
	}
}
