package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func seedPrunableAndActiveJobs(t *testing.T, store *jobstore.Store, runStore *runstore.Store, base time.Time) (oldFailedRunID, activeWaitingRunID string) {
	t.Helper()
	ctx := t.Context()
	store.SetClock(func() time.Time { return base })

	// Create an old failed job with events, patch, progress, and checkpoint.
	oldTicket, _, err := store.CreateTicket(ctx, jobstore.NewTicket{
		Source:    "api",
		Repo:      "owner/repo",
		Title:     "Old failed job",
		Body:      "Fix old issue",
		Agent:     "default",
		CreatedBy: "alice",
		SourceKey: "api:retention-old-failed",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.QueueRun(ctx, oldTicket.ID, runnerv1.StepsHarness, nil); err != nil {
		t.Fatal(err)
	}
	claim1, err := store.ClaimRun(ctx, "runner-1", []string{runnerv1.StepsHarness}, base.Add(time.Hour), nil)
	if err != nil || claim1 == nil {
		t.Fatalf("ClaimRun old = (%+v, %v)", claim1, err)
	}
	if _, err := runStore.IngestEvents(ctx, claim1.Run.ID, []json.RawMessage{
		json.RawMessage(`{"sequence":1,"time":"2026-10-01T10:00:00Z","type":"step.started","message":"name=work"}`),
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.CompleteRun(ctx, runstore.Completion{
		RunID:      claim1.Run.ID,
		Status:     runs.Failed,
		FailedStep: "work",
		Patch:      []byte("patch-old"),
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "work", HeadSHA: "aaa", BaseRef: "main", Patch: []byte("cp-old")},
	}, jobs.RunEnded{}, nil, nil); err != nil {
		t.Fatal(err)
	}

	// Create an old waiting gate job that must never be pruned.
	waitTicket, _, err := store.CreateTicket(ctx, jobstore.NewTicket{
		Source:    "api",
		Repo:      "owner/repo",
		Title:     "Old waiting gate",
		Body:      "Approve spec",
		Agent:     "default",
		CreatedBy: "alice",
		SourceKey: "api:retention-old-waiting",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.QueueRun(ctx, waitTicket.ID, runnerv1.StepsHarness, nil); err != nil {
		t.Fatal(err)
	}
	claim2, err := store.ClaimRun(ctx, "runner-1", []string{runnerv1.StepsHarness}, base.Add(time.Hour), nil)
	if err != nil || claim2 == nil {
		t.Fatalf("ClaimRun wait = (%+v, %v)", claim2, err)
	}
	if _, err := runStore.IngestEvents(ctx, claim2.Run.ID, []json.RawMessage{
		json.RawMessage(`{"sequence":1,"time":"2026-10-01T10:00:00Z","type":"step.started","message":"name=spec"}`),
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.CompleteRun(ctx, runstore.Completion{
		RunID:      claim2.Run.ID,
		Status:     runs.Waiting,
		Patch:      []byte("patch-wait"),
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve-spec", HeadSHA: "bbb", BaseRef: "main", Patch: []byte("cp-wait")},
	}, pausedAt("approve-spec", "Approve?"), nil, nil); err != nil {
		t.Fatal(err)
	}

	return claim1.Run.ID, claim2.Run.ID
}

func TestLeaderOnlyRetentionPrunerLogsAndProtectsWaitingJobs(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	stores := openTestStores(t)
	store := stores.Tickets
	ctx := t.Context()

	base := time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)
	oldFailedRunID, activeWaitingRunID := seedPrunableAndActiveJobs(t, store, stores.Runs, base)

	// Advance store clock past configured retention windows (5 days for blobs, 2 days for checkpoints).
	later := func() time.Time { return base.Add(10 * 24 * time.Hour) }
	store.SetClock(later)
	stores.Leases.SetClock(later)

	retentionDays := 5
	checkpointDays := 2
	cfg := testConfig()
	cfg.Server.RetentionDays = &retentionDays
	cfg.Server.CheckpointRetentionDays = &checkpointDays

	// Hold the leader lease with another holder so standby does NOT prune.
	acquired, err := stores.Leases.AcquireOrRenew(ctx, defaultLeaderLeaseName, "other-leader", 30*time.Second)
	if err != nil || !acquired {
		t.Fatalf("AcquireOrRenew(other-leader) = (%v, %v)", acquired, err)
	}

	var standbyLog syncBuffer
	standby, err := New(cfg, stores, testFactory(), "v1", &standbyLog)
	if err != nil {
		t.Fatal(err)
	}
	standby.retentionPruneInterval = 20 * time.Millisecond
	standby.leaderCfg = leaderConfig{
		holderID:        "cp_standby",
		ttl:             10 * time.Second,
		renewInterval:   200 * time.Millisecond,
		acquireInterval: 50 * time.Millisecond,
		rpcTimeout:      2 * time.Second,
		safetyMargin:    500 * time.Millisecond,
		releaseTimeout:  2 * time.Second,
		drainTimeout:    2 * time.Second,
	}

	standbyCtx, cancelStandby := context.WithCancel(ctx)
	standbyDone := make(chan struct{})
	go func() {
		defer close(standbyDone)
		standby.runLeaderSupervisorWithDrain(standbyCtx, nil)
	}()

	time.Sleep(150 * time.Millisecond)
	// Standby must not have pruned while another leader holds the lease.
	if _, err := stores.Runs.Checkpoint(ctx, oldFailedRunID); err != nil {
		t.Fatalf("standby pruned checkpoint while not leader: %v", err)
	}
	if _, err := stores.Runs.Patch(ctx, oldFailedRunID); err != nil {
		t.Fatalf("standby pruned patch while not leader: %v", err)
	}
	cancelStandby()
	<-standbyDone

	// Release the other leader's lease and start the active leader.
	if err := stores.Leases.Release(ctx, defaultLeaderLeaseName, "other-leader"); err != nil {
		t.Fatal(err)
	}

	var leaderLog syncBuffer
	leader, err := New(cfg, stores, testFactory(), "v1", &leaderLog)
	if err != nil {
		t.Fatal(err)
	}
	leader.retentionPruneInterval = 25 * time.Millisecond
	leader.leaderCfg = standby.leaderCfg
	leader.leaderCfg.holderID = "cp_leader"

	leaderCtx, cancelLeader := context.WithCancel(ctx)
	leaderDone := make(chan struct{})
	go func() {
		defer close(leaderDone)
		leader.runLeaderSupervisorWithDrain(leaderCtx, nil)
	}()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(leaderLog.String(), "pruned expired run blobs") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	cancelLeader()
	<-leaderDone

	gotLog := leaderLog.String()
	wantLog := "jidoka: pruned expired run blobs (events=1 patches=1 progress=1 checkpoints=1)"
	if !strings.Contains(gotLog, wantLog) {
		t.Fatalf("leader log = %q, want substring %q", gotLog, wantLog)
	}

	// Old failed run's blobs are pruned.
	if _, err := stores.Runs.Checkpoint(ctx, oldFailedRunID); !errors.Is(err, runstore.ErrNotFound) {
		t.Fatalf("old failed checkpoint = %v, want ErrNotFound", err)
	}
	if _, err := stores.Runs.Patch(ctx, oldFailedRunID); !errors.Is(err, runstore.ErrNotFound) {
		t.Fatalf("old failed patch = %v, want ErrNotFound", err)
	}
	if page, err := stores.Runs.Events(ctx, oldFailedRunID, 0); err != nil || len(page.Events) != 0 {
		t.Fatalf("old failed events = (%d, %v), want 0", len(page.Events), err)
	}
	if progress, err := stores.Runs.Progress(ctx, oldFailedRunID); err != nil || progress.Step != "" {
		t.Fatalf("old failed progress = (%+v, %v), want empty", progress, err)
	}

	// Active waiting gate job's blobs and checkpoint are completely preserved.
	if _, err := stores.Runs.Checkpoint(ctx, activeWaitingRunID); err != nil {
		t.Fatalf("active waiting checkpoint lost: %v", err)
	}
	if _, err := stores.Runs.Patch(ctx, activeWaitingRunID); err != nil {
		t.Fatalf("active waiting patch lost: %v", err)
	}
	if page, err := stores.Runs.Events(ctx, activeWaitingRunID, 0); err != nil || len(page.Events) != 1 {
		t.Fatalf("active waiting events = (%d, %v), want 1", len(page.Events), err)
	}
}

func TestRetentionPruneDeletesFactorySnapshotsNoRunNeeds(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	stores := openTestStores(t)
	store := stores.Tickets
	ctx := t.Context()
	base := time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return base })
	stores.Factory.SetClock(func() time.Time { return base })
	for _, hash := range []string{"unused", "queued"} {
		ticket, _, err := store.CreateTicket(ctx, jobstore.NewTicket{Source: "api", Repo: "owner/repo", Title: hash, Body: "Work", Agent: "default", CreatedBy: "alice", SourceKey: "api:snapshot-prune-" + hash})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.QueueRun(ctx, ticket.ID, runnerv1.StepsHarness, stores.Factory.ForRun(hash, []byte(hash))); err != nil {
			t.Fatal(err)
		}
		if hash == "unused" {
			// Cancelling the job ends its queued run.
			if _, err := store.Cancel(ctx, ticket.ID, "alice"); err != nil {
				t.Fatal(err)
			}
		}
	}
	store.SetClock(func() time.Time { return base.Add(24 * time.Hour) })
	stores.Factory.SetClock(func() time.Time { return base.Add(24 * time.Hour) })

	server, err := New(testConfig(), stores, testFactory(), "v1", &syncBuffer{})
	if err != nil {
		t.Fatal(err)
	}
	server.pruneRunBlobsOnce(ctx)

	if _, err := stores.Factory.Snapshot(ctx, "unused"); !errors.Is(err, factory.ErrNotFound) {
		t.Fatalf("unused snapshot = %v, want ErrNotFound", err)
	}
	if _, err := stores.Factory.Snapshot(ctx, "queued"); err != nil {
		t.Fatalf("snapshot of a queued run lost: %v", err)
	}
}

func TestReloadUpdatesRetentionSettingsLive(t *testing.T) {
	fakegh.Install(t, "jidoka-bot")
	dir := t.TempDir()
	factoryDir := filepath.Join(dir, "factory")
	writeFile(t, filepath.Join(factoryDir, "presets", "default.yaml"), "description: Default test preset.\nsteps:\n  - name: work\n    run: \"true\"\n")
	cfgPath := filepath.Join(dir, "config.yaml")
	writeFile(t, cfgPath, "server:\n  listen: 127.0.0.1:0\n  database: .jidoka/tickets.db\n  factory: factory\n  default_preset: default\ngithub:\n  handle: jidoka-bot\n  repositories:\n    - owner/repo\n")

	loadedCfg, err := config.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	loadedFactory, err := factory.Load(loadedCfg.Server.Factory)
	if err != nil {
		t.Fatal(err)
	}
	stores := openTestStores(t)
	srv, err := New(loadedCfg, stores, loadedFactory, "v1", io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, cfgPath, "server:\n  listen: 127.0.0.1:0\n  database: .jidoka/tickets.db\n  factory: factory\n  default_preset: default\n  retention_days: 14\n  checkpoint_retention_days: 3\ngithub:\n  handle: jidoka-bot\n  repositories:\n    - owner/repo\n")

	res, err := srv.Reload(t.Context())
	if err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if len(res.RestartNeeded) != 0 {
		t.Fatalf("RestartNeeded = %v, want empty", res.RestartNeeded)
	}
	for _, want := range []string{
		"server.retention_days: 30 -> 14",
		"server.checkpoint_retention_days: 7 -> 3",
	} {
		if !slices.Contains(res.Changed, want) {
			t.Fatalf("Changed = %v, missing %q", res.Changed, want)
		}
	}
	st := srv.state()
	if st.config.Server.EffectiveRetentionDays() != 14 || st.config.Server.EffectiveCheckpointRetentionDays() != 3 {
		t.Fatalf("reloaded retention = (%d, %d), want (14, 3)", st.config.Server.EffectiveRetentionDays(), st.config.Server.EffectiveCheckpointRetentionDays())
	}
}
