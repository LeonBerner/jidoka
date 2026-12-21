package controlplane

import (
	"cmp"
	"slices"
	"strings"
	"sync"
)

type change struct {
	job    string
	run    string
	output bool
}

type feed struct {
	mu       sync.Mutex
	watchers map[*watcher]struct{}
	closed   chan struct{}
	once     sync.Once
}

func newFeed() *feed {
	return &feed{watchers: map[*watcher]struct{}{}, closed: make(chan struct{})}
}

func (f *feed) publish(c change) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for w := range f.watchers {
		if w.job == "" || w.job == c.job {
			w.add(c)
		}
	}
}

func (f *feed) watch(job string) (w *watcher, cancel func()) {
	w = newWatcher(job)
	f.mu.Lock()
	f.watchers[w] = struct{}{}
	f.mu.Unlock()
	return w, func() {
		f.mu.Lock()
		delete(f.watchers, w)
		f.mu.Unlock()
	}
}

func (f *feed) close() { f.once.Do(func() { close(f.closed) }) }

type watcher struct {
	job string

	mu      sync.Mutex
	pending map[change]struct{}
	wake    chan struct{}
}

func newWatcher(job string) *watcher {
	return &watcher{job: job, pending: map[change]struct{}{}, wake: make(chan struct{}, 1)}
}

func (w *watcher) add(c change) {
	w.mu.Lock()
	w.pending[c] = struct{}{}
	w.mu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default: // A signal is already waiting, and take will see this change too.
	}
}

func (w *watcher) take() []change {
	w.mu.Lock()
	taken := make([]change, 0, len(w.pending))
	for c := range w.pending {
		taken = append(taken, c)
	}
	clear(w.pending)
	w.mu.Unlock()
	slices.SortFunc(taken, func(a, b change) int {
		return cmp.Or(strings.Compare(a.job, b.job), strings.Compare(a.run, b.run))
	})
	return taken
}
