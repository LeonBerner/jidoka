package controlplane

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/githubapp"
)

const (
	githubCacheTTL             = 30 * time.Second
	maxConcurrentGitHubLookups = 4
)

type githubLookupKind int

const (
	identityLookup githubLookupKind = iota
	installedLookup
	accessLookup
)

type githubLookup struct {
	kind       githubLookupKind
	repository string
}

func repoLookup(kind githubLookupKind, repository string) githubLookup {
	return githubLookup{kind: kind, repository: strings.ToLower(repository)}
}

type githubAnswer struct {
	value   any
	expires time.Time
}

// githubLookupCache keeps only successful answers, so an install of the GitHub App
// or the end of a transient error shows at once.
type githubLookupCache struct {
	mu      sync.Mutex
	gen     uint64
	answers map[githubLookup]githubAnswer
}

func (c *githubLookupCache) get(key githubLookup, now time.Time) (value any, ok bool, gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if answer, ok := c.answers[key]; ok && now.Before(answer.expires) {
		return answer.value, true, c.gen
	}
	return nil, false, c.gen
}

// set drops an answer whose lookup started before an invalidation, which gen
// shows.
func (c *githubLookupCache) set(key githubLookup, value any, expires time.Time, gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen != gen {
		return
	}
	if c.answers == nil {
		c.answers = map[githubLookup]githubAnswer{}
	}
	c.answers[key] = githubAnswer{value: value, expires: expires}
}

func (c *githubLookupCache) delete(key githubLookup) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.answers, key)
}

func (c *githubLookupCache) invalidate(keys ...githubLookup) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	for _, key := range keys {
		delete(c.answers, key)
	}
}

func (c *githubLookupCache) invalidateRepo(repository string) {
	c.invalidate(repoLookup(installedLookup, repository), repoLookup(accessLookup, repository))
}

func (c *githubLookupCache) invalidateAccess(repository string) {
	c.invalidate(repoLookup(accessLookup, repository))
}

func (c *githubLookupCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	clear(c.answers)
}

type forgeLookups struct {
	current *current
	now     func() time.Time
	cache   githubLookupCache
	slots   chan struct{}
}

func newForgeLookups(current *current, now func() time.Time) *forgeLookups {
	return &forgeLookups{current: current, now: now, slots: make(chan struct{}, maxConcurrentGitHubLookups)}
}

func (l *forgeLookups) acquireGitHubSlot(ctx context.Context) (func(), error) {
	select {
	case l.slots <- struct{}{}:
		return func() { <-l.slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func cachedLookup[T any](ctx context.Context, l *forgeLookups, key githubLookup, refresh bool, look func() (T, error)) (T, error) {
	var none T
	cached, ok, gen := l.cache.get(key, l.now())
	if ok && !refresh {
		return cached.(T), nil
	}
	release, err := l.acquireGitHubSlot(ctx)
	if err != nil {
		return none, err
	}
	defer release()
	value, err := look()
	if err != nil {
		l.cache.delete(key)
		return none, err
	}
	l.cache.set(key, value, l.now().Add(githubCacheTTL), gen)
	return value, nil
}

func (l *forgeLookups) appIdentity(ctx context.Context, app githubApp, refresh bool) (githubapp.Identity, error) {
	return cachedLookup(ctx, l, githubLookup{kind: identityLookup}, refresh, func() (githubapp.Identity, error) {
		return app.Identity(ctx)
	})
}

func (l *forgeLookups) appInstalled(ctx context.Context, app githubApp, repository string, refresh bool) error {
	_, err := cachedLookup(ctx, l, repoLookup(installedLookup, repository), refresh, func() (bool, error) {
		return true, app.Installed(ctx, repository)
	})
	return err
}

func (l *forgeLookups) repoAccess(ctx context.Context, repository string, refresh bool) (forge.Access, error) {
	return cachedLookup(ctx, l, repoLookup(accessLookup, repository), refresh, func() (forge.Access, error) {
		host, repo, err := l.current.Settings().Forges.Resolve(repository)
		if err != nil {
			return forge.Access{}, err
		}
		return host.Access(ctx, repo)
	})
}
