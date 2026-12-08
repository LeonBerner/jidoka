package controlplane

import (
	"cmp"
	"slices"
	"strings"
	"sync"
)

// change says a job changed. It is what the stores report once a transaction
// commits, and all a stream needs to know to read the database again.
type change struct {
	job string // the job that changed
	run string // the run of it that changed, or "" for a change to the job itself
	// output means the run only sent output, which a job-level stream does not report.
	output bool
}

// feed fans the changes the stores report out to the streams that watch them.
// It is in memory: the changes of other processes reach it through hear. A
// watcher is only woken: the database is the truth, so a stream that merges or
// misses a wake loses nothing.
type feed struct {
	mu       sync.Mutex
	watchers map[*watcher]struct{}
	closed   chan struct{}
	once     sync.Once
}

func newFeed() *feed {
	return &feed{watchers: map[*watcher]struct{}{}, closed: make(chan struct{})}
}

// publish hands a change to every watcher of its job. It never blocks, and it
// drops nothing: a watcher keeps the distinct changes it has not taken yet.
func (f *feed) publish(c change) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for w := range f.watchers {
		if w.job == "" || w.job == c.job {
			w.add(c)
		}
	}
}

// watch subscribes to the changes of one job, or of every job when job is "".
// cancel unsubscribes, and the caller must call it.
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

// close ends every stream, so that shutting the server down does not wait on
// them. It is safe to call twice.
func (f *feed) close() { f.once.Do(func() { close(f.closed) }) }

// watcher is one stream's place in the feed.
type watcher struct {
	job string

	mu      sync.Mutex
	pending map[change]struct{}
	wake    chan struct{} // holds at most one signal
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

// take returns the distinct changes since the last take, ordered by job and run.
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
