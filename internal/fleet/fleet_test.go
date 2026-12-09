package fleet

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/identity"
)

// runs counts the running runs of each runner, as the run data would.
type runs map[string]int

func (r runs) RunningOn(_ context.Context, _ *sql.Tx, runner string) (int, error) {
	return r[runner], nil
}

func openStore(t *testing.T, running runs) (*Store, *database.DB) {
	t.Helper()
	db := databasetest.Open(t)
	return New(db, running), db
}

func list(t *testing.T, store *Store) []Runner {
	t.Helper()
	runners, err := store.Runners(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return runners
}

func TestRecordRunnerKeepsTheLatestDescription(t *testing.T) {
	store, _ := openStore(t, nil)
	if err := store.RecordRunner(t.Context(), "mac-mini", runnerv1.Hello{Harnesses: []string{"claude"}, Labels: []string{"MacOS", "arm64", "macos"}, Isolation: runnerv1.IsolationProcess, Kind: "local"}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordRunner(t.Context(), "cluster", runnerv1.Hello{Harnesses: []string{"claude", "codex"}, Labels: []string{"gpu", "k8s"}, Isolation: runnerv1.IsolationGVisor, Kind: "kubernetes", Slots: 8}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordRunner(t.Context(), "mac-mini", runnerv1.Hello{Labels: []string{"macos"}, Kind: "local", Slots: 2}); err != nil {
		t.Fatal(err)
	}
	runners := list(t, store)
	if len(runners) != 2 || runners[0].Name != "cluster" || runners[1].Name != "mac-mini" {
		t.Fatalf("runners = %+v", runners)
	}
	cluster, mini := runners[0], runners[1]
	if cluster.Kind != "kubernetes" || cluster.Isolation != runnerv1.IsolationGVisor || cluster.Slots != 8 || strings.Join(cluster.Harnesses, ",") != "claude,codex" || strings.Join(cluster.Labels, ",") != "gpu,k8s" {
		t.Fatalf("cluster = %+v", cluster)
	}
	if mini.Slots != 2 || mini.Isolation != runnerv1.IsolationNone || mini.Harnesses == nil || len(mini.Harnesses) != 0 || strings.Join(mini.Labels, ",") != "macos" {
		t.Fatalf("mac-mini = %+v", mini)
	}
}

// A runner names its own labels and isolation, so a stolen runner token could
// claim runs meant for other runners. Its first hello pins the most it may
// claim: later hellos may say less, never more, until an admin removes it.
func TestARunnerClaimsNoMoreThanItsFirstHello(t *testing.T) {
	store, _ := openStore(t, nil)
	now := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })
	record := func(labels []string, isolation runnerv1.Isolation) error {
		return store.RecordRunner(t.Context(), "laptop", runnerv1.Hello{Kind: "local", Slots: 1, Labels: labels, Isolation: isolation})
	}
	if err := record([]string{"gpu", "linux"}, runnerv1.IsolationProcess); err != nil {
		t.Fatal(err)
	}
	if err := record([]string{"linux"}, runnerv1.IsolationNone); err != nil {
		t.Fatalf("saying less: %v", err)
	}
	if err := record([]string{"gpu", "linux"}, runnerv1.IsolationProcess); err != nil {
		t.Fatalf("saying the first hello again: %v", err)
	}
	for name, err := range map[string]error{
		"a new label":        record([]string{"deploy", "gpu", "linux"}, runnerv1.IsolationProcess),
		"stronger isolation": record([]string{"gpu"}, runnerv1.IsolationGVisor),
	} {
		if !errors.Is(err, ErrBeyondFirstHello) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if runners := list(t, store); strings.Join(runners[0].Labels, ",") != "gpu,linux" || runners[0].Isolation != runnerv1.IsolationProcess {
		t.Fatalf("a refused hello changed the runner: %+v", runners[0])
	}

	now = now.Add(time.Hour)
	if err := store.RemoveRunner(t.Context(), "laptop", now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := record([]string{"deploy"}, runnerv1.IsolationGVisor); err != nil {
		t.Fatalf("a removed runner registers again: %v", err)
	}
}

func TestRecordRunnerTreatsNoSlotsAsOne(t *testing.T) {
	store, _ := openStore(t, nil)
	if err := store.RecordRunner(t.Context(), "old-runner", runnerv1.Hello{Harnesses: []string{"claude"}}); err != nil {
		t.Fatal(err)
	}
	if runners := list(t, store); runners[0].Slots != 1 || runners[0].Labels == nil || len(runners[0].Labels) != 0 {
		t.Fatalf("runner = %+v", runners[0])
	}
}

func TestTouchRunnerMovesLastContact(t *testing.T) {
	store, _ := openStore(t, nil)
	now := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })
	if err := store.RecordRunner(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"claude"}, Kind: "local", Slots: 1}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if err := store.TouchRunner(t.Context(), "runner-1"); err != nil {
		t.Fatal(err)
	}
	if err := store.TouchRunner(t.Context(), "never-polled"); err != nil {
		t.Fatal(err)
	}
	runners := list(t, store)
	if len(runners) != 1 || !runners[0].LastContact.Equal(now) {
		t.Fatalf("runners = %+v", runners)
	}
}

func TestRemoveRunnerForgetsAnIdleOfflineRunner(t *testing.T) {
	store, _ := openStore(t, runs{"runner-1": 1})
	now := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })
	for _, name := range []string{"old-laptop", "runner-1", "mac-mini"} {
		if err := store.RecordRunner(t.Context(), name, runnerv1.Hello{Harnesses: []string{"claude"}, Kind: "local", Slots: 1}); err != nil {
			t.Fatal(err)
		}
	}
	now = now.Add(time.Hour)
	if err := store.TouchRunner(t.Context(), "mac-mini"); err != nil {
		t.Fatal(err)
	}
	onlineSince := now.Add(-time.Minute)

	if err := store.RemoveRunner(t.Context(), "runner-1", onlineSince); !errors.Is(err, ErrRunnerBusy) {
		t.Fatalf("removing a runner with a running job: err = %v", err)
	}
	if err := store.RemoveRunner(t.Context(), "mac-mini", onlineSince); !errors.Is(err, ErrRunnerOnline) {
		t.Fatalf("removing an online runner: err = %v", err)
	}
	if err := store.RemoveRunner(t.Context(), "nobody", onlineSince); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removing an unknown runner: err = %v", err)
	}
	if err := store.RemoveRunner(t.Context(), "old-laptop", onlineSince); err != nil {
		t.Fatal(err)
	}
	runners := list(t, store)
	if len(runners) != 2 || runners[0].Name != "mac-mini" || runners[1].Name != "runner-1" {
		t.Fatalf("runners = %+v", runners)
	}
	// A removed runner that asks for work again is back.
	if err := store.RecordRunner(t.Context(), "old-laptop", runnerv1.Hello{Kind: "local", Slots: 1}); err != nil {
		t.Fatal(err)
	}
	if runners := list(t, store); len(runners) != 3 {
		t.Fatalf("runners = %+v", runners)
	}
}

func TestForgettingAMissingRunnerIsNotAnError(t *testing.T) {
	store, db := openStore(t, nil)
	err := db.InTx(t.Context(), func(tx *sql.Tx) error {
		return store.ForgetRunner(t.Context(), tx, "nobody")
	})
	if err != nil {
		t.Fatal(err)
	}
}

// openStoreWithIdentity opens identity beside the fleet on one database, as the
// control plane does: identity tells the fleet when a token ends.
func openStoreWithIdentity(t *testing.T) (*Store, *identity.Store) {
	t.Helper()
	db := databasetest.Open(t)
	store := New(db, runs{})
	return store, identity.New(db, store)
}

func TestRevokingATokenRemovesItsRunner(t *testing.T) {
	store, people := openStoreWithIdentity(t)
	if _, err := people.CreateToken(t.Context(), "runner-1", identity.RoleAll); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordRunner(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"claude"}, Kind: "local", Slots: 1}); err != nil {
		t.Fatal(err)
	}
	if err := people.RevokeToken(t.Context(), "runner-1"); err != nil {
		t.Fatal(err)
	}
	if runners := list(t, store); len(runners) != 0 {
		t.Fatalf("runners = %+v", runners)
	}
}

func TestRegeneratingATokenRemovesItsRunner(t *testing.T) {
	store, people := openStoreWithIdentity(t)
	if _, err := people.CreateToken(t.Context(), "vm-1", identity.RoleRunner); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordRunner(t.Context(), "vm-1", runnerv1.Hello{Harnesses: []string{"claude"}, Kind: "local", Slots: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := people.RegenerateToken(t.Context(), "vm-1", identity.Maker{}); err != nil {
		t.Fatal(err)
	}
	if runners := list(t, store); len(runners) != 0 {
		t.Fatalf("runners after regenerate = %+v", runners)
	}
}
