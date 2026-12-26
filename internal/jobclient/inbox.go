package jobclient

import (
	"sync"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
)

const (
	mostEvents     = 1000
	mostEventBytes = 4 << 20
)

type message struct {
	name  string
	event *tsunev1.JobEvent
}

type news struct {
	connection Connection
	readAgain  bool
	names      []string
	events     []*tsunev1.JobEvent
}

// inbox keeps the news that the caller did not take yet, each name of a job or a run once.
type inbox struct {
	mu    sync.Mutex
	moved *sync.Cond
	end   error

	news       news
	untold     bool
	named      map[string]bool
	eventBytes int
}

func newInbox() *inbox {
	i := &inbox{named: map[string]bool{}}
	i.moved = sync.NewCond(&i.mu)
	return i
}

func (i *inbox) next() (news, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	for !i.untold && i.end == nil {
		i.moved.Wait()
	}
	if !i.untold {
		return news{}, i.end
	}
	told := i.news
	i.news, i.untold, i.eventBytes = news{connection: told.connection}, false, 0
	clear(i.named)
	i.moved.Broadcast()
	return told, nil
}

func (i *inbox) connectionIs(state State, why error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.news.connection = Connection{State: state, Why: why}
	i.news.readAgain = i.news.readAgain || state == Connected
	i.tell()
}

// take waits while too many events are in the inbox, because each event must reach the caller.
func (i *inbox) take(next message) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if next.event != nil {
		for i.end == nil && (len(i.news.events) >= mostEvents || i.eventBytes >= mostEventBytes) {
			i.moved.Wait()
		}
		i.news.events = append(i.news.events, next.event)
		i.eventBytes += len(next.event.Body)
		i.tell()
	}
	if next.name != "" && !i.named[next.name] {
		i.named[next.name] = true
		i.news.names = append(i.news.names, next.name)
		i.tell()
	}
}

func (i *inbox) tell() {
	i.untold = i.end == nil
	i.moved.Broadcast()
}

func (i *inbox) finish(err error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.end = err
	i.moved.Broadcast()
}

// stop also drops the news, because a caller that cancels wants the end at once.
func (i *inbox) stop(err error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.end, i.untold = err, false
	i.moved.Broadcast()
}
