package fleet

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/fleet/internal/sqlitedb"
)

// RecordRunner stores what a runner said about itself in its hello when it
// asked for work. A runner names its own labels and isolation, so its first
// hello is the most it may claim: a later one that claims a label or stronger
// isolation the first did not is ErrBeyondFirstHello, until the runner is
// removed or its token revoked or regenerated.
func (s *Store) RecordRunner(ctx context.Context, name string, hello runnerv1.Hello) error {
	normalizedLabels, err := config.NormalizeLabels(hello.Labels)
	if err != nil {
		return err
	}
	var probedFlag int64
	if hello.Probed {
		probedFlag = 1
	}
	said := sqlitedb.UpdateRunnerParams{
		Name:        name,
		Kind:        hello.Kind,
		Harnesses:   strings.Join(hello.Harnesses, ","),
		Labels:      strings.Join(normalizedLabels, ","),
		Isolation:   hello.Isolation.String(),
		Slots:       int64(max(hello.Slots, 1)),
		LastContact: database.Stamp(s.now()),
		Probed:      probedFlag,
	}
	return s.db.InTx(ctx, func(tx *sql.Tx) error {
		queries := s.bind(tx)
		first := sqlitedb.AddRunnerParams{Name: said.Name, Kind: said.Kind, Harnesses: said.Harnesses, Labels: said.Labels, Isolation: said.Isolation, Slots: said.Slots, LastContact: said.LastContact, Probed: said.Probed}
		if err := queries.AddRunner(ctx, first); err != nil {
			return err
		}
		allowed, err := queries.GetRunnerAllowance(ctx, name)
		if err != nil {
			return err
		}
		allowedIsolation, err := runnerv1.ParseIsolation(allowed.AllowedIsolation)
		if err != nil {
			return err
		}
		allowedLabels := split(allowed.AllowedLabels)
		for _, label := range normalizedLabels {
			if !slices.Contains(allowedLabels, label) {
				return fmt.Errorf("%w: label %q is not one of %q", ErrBeyondFirstHello, label, allowedLabels)
			}
		}
		if !allowedIsolation.Covers(hello.Isolation) {
			return fmt.Errorf("%w: isolation %s is stronger than %s", ErrBeyondFirstHello, hello.Isolation, allowedIsolation)
		}
		return queries.UpdateRunner(ctx, said)
	})
}

// TouchRunner notes that a runner made contact. A runner with every slot busy
// stops asking for work, so its heartbeats are what keep it online.
func (s *Store) TouchRunner(ctx context.Context, name string) error {
	return s.pool.TouchRunner(ctx, sqlitedb.TouchRunnerParams{LastContact: database.Stamp(s.now()), Name: name})
}

// ForgetRunner removes a runner from the fleet inside the caller's
// transaction tx. It is no error when there is none: a runner that asks for
// work again comes back.
func (s *Store) ForgetRunner(ctx context.Context, tx *sql.Tx, name string) error {
	return s.bind(tx).DeleteRunner(ctx, name)
}

// RemoveRunner forgets a runner that has not made contact since onlineSince
// and holds no running job, such as a machine that was taken out of service.
// A runner that asks for work again comes back.
func (s *Store) RemoveRunner(ctx context.Context, name string, onlineSince time.Time) error {
	return s.db.InTx(ctx, func(tx *sql.Tx) error {
		queries := s.bind(tx)
		contact, err := queries.LockRunnerContact(ctx, name)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if at := parseStamp(contact); at != nil && !at.Before(onlineSince) {
			return ErrRunnerOnline
		}
		running, err := s.runs.RunningOn(ctx, tx, name)
		if err != nil {
			return err
		}
		if running > 0 {
			return ErrRunnerBusy
		}
		return queries.DeleteRunner(ctx, name)
	})
}

// Runners returns every runner, by name.
func (s *Store) Runners(ctx context.Context) ([]Runner, error) {
	rows, err := s.pool.ListRunners(ctx)
	if err != nil {
		return nil, err
	}
	runners := make([]Runner, 0, len(rows))
	for _, row := range rows {
		// A level this version does not know reads as none, as on the wire.
		isolation, _ := runnerv1.ParseIsolation(row.Isolation)
		runner := Runner{
			Name:      row.Name,
			Kind:      row.Kind,
			Harnesses: split(row.Harnesses),
			Labels:    split(row.Labels),
			Isolation: isolation,
			Probed:    row.Probed != 0,
			Slots:     int(row.Slots),
		}
		if at := parseStamp(row.LastContact); at != nil {
			runner.LastContact = *at
		}
		runners = append(runners, runner)
	}
	return runners, nil
}

// split is a comma-separated list as a slice, which is empty, not nil, for no items.
func split(list string) []string {
	if list == "" {
		return []string{}
	}
	return strings.Split(list, ",")
}
