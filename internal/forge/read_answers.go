package forge

import (
	"context"
	"sync"
	"time"
)

type readAnswers struct {
	mu    sync.Mutex
	known map[string]*readAnswer
}

type readAnswer struct {
	// mu is held while the forge is asked.
	mu     sync.Mutex
	yes    bool
	at     time.Time
	failed time.Time
	err    error
}

// The question outlives the caller who asked it, since others may wait for its
// answer.
func (a *readAnswers) get(ctx context.Context, key string, now func() time.Time, ask func(context.Context) (bool, error)) (bool, error) {
	answer := a.entry(key, now())
	answer.mu.Lock()
	defer answer.mu.Unlock()
	asked := now()
	if !answer.at.IsZero() && asked.Sub(answer.at) < readFresh {
		return answer.yes, nil
	}
	if answer.err == nil || asked.Sub(answer.failed) >= readRetry {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readTimeout)
		yes, err := ask(ctx)
		cancel()
		if err == nil {
			answer.yes, answer.at, answer.err = yes, asked, nil
			return yes, nil
		}
		if !IsTransient(err) {
			// The forge refused for good, so what it said before no longer counts.
			answer.at = time.Time{}
		}
		answer.failed, answer.err = asked, err
	}
	if !answer.at.IsZero() && asked.Sub(answer.at) < maxReadAge {
		return answer.yes, nil
	}
	return false, answer.err
}

func (a *readAnswers) learn(key string, yes bool, at time.Time) {
	answer := a.entry(key, at)
	if !answer.mu.TryLock() {
		return
	}
	defer answer.mu.Unlock()
	if at.After(answer.at) {
		answer.yes, answer.at, answer.err = yes, at, nil
	}
}

func (a *readAnswers) entry(key string, now time.Time) *readAnswer {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.known == nil {
		a.known = map[string]*readAnswer{}
	}
	if found, ok := a.known[key]; ok {
		return found
	}
	for each, held := range a.known {
		// Another call asks the forge about a locked one now.
		if !held.mu.TryLock() {
			continue
		}
		if now.Sub(held.at) >= maxReadAge && now.Sub(held.failed) >= maxReadAge {
			delete(a.known, each)
		}
		held.mu.Unlock()
	}
	found := &readAnswer{}
	a.known[key] = found
	return found
}
