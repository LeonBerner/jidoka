package rexrunner

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
)

type host struct {
	config.RexHost
	server server
	runs   int
}

type hosts struct {
	mu  sync.Mutex
	all []*host
}

func (h *hosts) take(ctx context.Context, retry time.Duration, waits func(error)) (*host, error) {
	for first := true; ; first = false {
		var away []*host
		var failures []error
		for {
			candidate := h.reserve(away)
			if candidate == nil {
				break
			}
			_, err := candidate.server.Instance(ctx)
			if err == nil {
				return candidate, nil
			}
			h.giveBack(candidate)
			away = append(away, candidate)
			failures = append(failures, err)
		}
		none := errors.Join(append([]error{errors.New("no Rex server has a free slot and answers")}, failures...)...)
		if first {
			waits(none)
		}
		if !pause(ctx, retry) {
			return nil, none
		}
	}
}

func (h *hosts) reserve(except []*host) *host {
	h.mu.Lock()
	defer h.mu.Unlock()
	var best *host
	for _, each := range h.all {
		if each.runs >= each.Slots || slices.Contains(except, each) {
			continue
		}
		if best == nil || each.runs*best.Slots < best.runs*each.Slots {
			best = each
		}
	}
	if best != nil {
		best.runs++
	}
	return best
}

func (h *hosts) giveBack(used *host) {
	h.mu.Lock()
	defer h.mu.Unlock()
	used.runs--
}
