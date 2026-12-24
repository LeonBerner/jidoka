package controlplane

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
)

const (
	defaultLeaderLeaseName       = "control-plane"
	defaultLeaseTTL              = 45 * time.Second
	defaultLeaseRenewInterval    = 15 * time.Second
	defaultLeaseAcquireInterval  = 2 * time.Second
	defaultLeaseRPCTimeout       = 5 * time.Second
	defaultLeaseSafetyMargin     = 5 * time.Second
	defaultLeaseReleaseTimeout   = 1500 * time.Millisecond
	defaultBackgroundDrainBudget = 8 * time.Second
)

type leaderConfig struct {
	leaseName       string
	holderID        string
	ttl             time.Duration
	renewInterval   time.Duration
	acquireInterval time.Duration
	rpcTimeout      time.Duration
	safetyMargin    time.Duration
	releaseTimeout  time.Duration
	drainTimeout    time.Duration
}

// leadership runs work in this process for as long as it holds the lease, which
// at most one process does.
type leadership struct {
	leases *database.Leases
	config leaderConfig
	now    func() time.Time
	log    io.Writer
	work   func(context.Context)
}

func (cfg leaderConfig) withDefaults() leaderConfig {
	if cfg.leaseName == "" {
		cfg.leaseName = defaultLeaderLeaseName
	}
	if cfg.holderID == "" {
		cfg.holderID = newHolderID()
	}
	if cfg.ttl <= 0 {
		cfg.ttl = defaultLeaseTTL
	}
	if cfg.renewInterval <= 0 {
		cfg.renewInterval = defaultLeaseRenewInterval
	}
	if cfg.acquireInterval <= 0 {
		cfg.acquireInterval = defaultLeaseAcquireInterval
	}
	if cfg.rpcTimeout <= 0 {
		cfg.rpcTimeout = defaultLeaseRPCTimeout
	}
	if cfg.safetyMargin <= 0 {
		cfg.safetyMargin = min(defaultLeaseSafetyMargin, cfg.ttl/4)
	}
	if cfg.releaseTimeout <= 0 {
		cfg.releaseTimeout = defaultLeaseReleaseTimeout
	}
	if cfg.drainTimeout <= 0 {
		cfg.drainTimeout = defaultBackgroundDrainBudget
	}
	return cfg
}

func newHolderID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("cp_%d", time.Now().UnixNano())
	}
	return "cp_" + hex.EncodeToString(buf)
}

func (s *Server) runBackgroundWorkers(ctx context.Context) {
	s.served.leading(true)
	defer s.served.leading(false)
	var wg sync.WaitGroup
	wg.Add(8)
	go func() {
		defer wg.Done()
		s.durable.Run(ctx)
	}()
	go func() {
		defer wg.Done()
		s.schedule.Run(ctx)
	}()
	go func() {
		defer wg.Done()
		s.runLinear(ctx)
	}()
	go func() {
		defer wg.Done()
		s.runGitHubIssues(ctx)
	}()
	go func() {
		defer wg.Done()
		s.runForgejoIssues(ctx)
	}()
	go func() {
		defer wg.Done()
		s.runAuthPrune(ctx)
	}()
	go func() {
		defer wg.Done()
		s.runRetention(ctx)
	}()
	go func() {
		defer wg.Done()
		s.runQueueGauges(ctx)
	}()
	wg.Wait()
}

// run stops the work when ctx ends, and gives up the lease unless drainCtx ends
// before the work does.
func (l leadership) run(ctx context.Context, drainCtx context.Context) {
	if l.leases == nil {
		l.work(ctx)
		return
	}
	cfg := l.config.withDefaults()

	var (
		leading         bool
		leaseValidUntil time.Time
		workerCancel    context.CancelFunc
		workerDone      chan struct{}
	)

	startWorkers := func() {
		wCtx, wCancel := context.WithCancel(ctx)
		wDone := make(chan struct{})
		go func() {
			defer close(wDone)
			l.work(wCtx)
		}()
		leading = true
		workerCancel = wCancel
		workerDone = wDone
	}

	stopWorkers := func(timeout time.Duration, deadlineCtx context.Context) bool {
		if !leading {
			return true
		}
		workerCancel()
		if deadlineCtx != nil {
			select {
			case <-workerDone:
				leading = false
				return true
			case <-deadlineCtx.Done():
				return false
			}
		}
		if timeout <= 0 {
			<-workerDone
			leading = false
			return true
		}
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case <-workerDone:
			leading = false
			return true
		case <-timer.C:
			return false
		}
	}

	for {
		if ctx.Err() != nil {
			break
		}
		attemptStart := l.now().UTC()
		rpcTimeout := cfg.rpcTimeout
		if leading {
			stepDownAt := leaseValidUntil.Add(-cfg.safetyMargin)
			remaining := stepDownAt.Sub(attemptStart)
			if remaining <= 0 {
				if l.log != nil {
					fmt.Fprintf(l.log, "jidoka: leader lease %q reached safety margin without renewal, stepping down\n", cfg.leaseName)
				}
				stopWorkers(0, nil)
				continue
			}
			if remaining < rpcTimeout {
				rpcTimeout = remaining
			}
		}
		rpcCtx, rpcCancel := context.WithTimeout(ctx, rpcTimeout)
		acquired, err := l.leases.AcquireOrRenew(rpcCtx, cfg.leaseName, cfg.holderID, cfg.ttl)
		rpcCancel()

		if ctx.Err() != nil {
			break
		}

		var nextWait time.Duration
		switch {
		case err == nil && acquired:
			leaseValidUntil = attemptStart.Add(cfg.ttl)
			if !leading {
				if l.log != nil {
					fmt.Fprintf(l.log, "jidoka: acquired leader lease %q (%s)\n", cfg.leaseName, cfg.holderID)
				}
				startWorkers()
			}
			nextWait = cfg.renewInterval
		case err == nil && !acquired:
			if leading {
				if l.log != nil {
					fmt.Fprintf(l.log, "jidoka: lost leader lease %q (%s), stepping down\n", cfg.leaseName, cfg.holderID)
				}
				stopWorkers(0, nil)
			}
			nextWait = cfg.acquireInterval
		default:
			if l.log != nil {
				fmt.Fprintf(l.log, "jidoka: leader lease %q check failed: %v\n", cfg.leaseName, err)
			}
			nextWait = cfg.acquireInterval
			if leading {
				stepDownAt := leaseValidUntil.Add(-cfg.safetyMargin)
				now := l.now().UTC()
				if !now.Before(stepDownAt) {
					if l.log != nil {
						fmt.Fprintf(l.log, "jidoka: leader lease %q nearing expiry after DB errors, stepping down\n", cfg.leaseName)
					}
					stopWorkers(0, nil)
				} else if remaining := stepDownAt.Sub(now); remaining < nextWait {
					nextWait = remaining
				}
			}
		}

		if leading {
			stepDownAt := leaseValidUntil.Add(-cfg.safetyMargin)
			if remaining := stepDownAt.Sub(l.now().UTC()); remaining < nextWait {
				nextWait = max(remaining, time.Millisecond)
			}
		}

		timer := time.NewTimer(nextWait)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}

	if leading {
		if stopWorkers(cfg.drainTimeout, drainCtx) {
			relCtx, relCancel := context.WithTimeout(context.Background(), cfg.releaseTimeout)
			if err := l.leases.Release(relCtx, cfg.leaseName, cfg.holderID); err != nil && l.log != nil {
				fmt.Fprintf(l.log, "jidoka: release leader lease %q failed: %v\n", cfg.leaseName, err)
			}
			relCancel()
		} else if l.log != nil {
			fmt.Fprintf(l.log, "jidoka: background workers did not exit before shutdown deadline; skipping lease release\n")
		}
	}
}
