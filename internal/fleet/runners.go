package fleet

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/database"
)

// RecordRunner stores what a runner said about itself when it asked for work.
func (s *Store) RecordRunner(ctx context.Context, name, kind string, harnesses, labels []string, slots int, probed bool) error {
	if slots < 1 {
		slots = 1
	}
	normalizedLabels, err := config.NormalizeLabels(labels)
	if err != nil {
		return err
	}
	probedFlag := 0
	if probed {
		probedFlag = 1
	}
	_, err = s.db.Q().ExecContext(ctx, `INSERT INTO runners(name,kind,harnesses,labels,slots,last_contact,probed) VALUES(?,?,?,?,?,?,?)
  ON CONFLICT(name) DO UPDATE SET kind=excluded.kind,harnesses=excluded.harnesses,labels=excluded.labels,slots=excluded.slots,last_contact=excluded.last_contact,probed=excluded.probed`,
		name, kind, strings.Join(harnesses, ","), strings.Join(normalizedLabels, ","), slots, database.Stamp(s.now()), probedFlag)
	return err
}

// TouchRunner notes that a runner made contact. A runner with every slot busy
// stops asking for work, so its heartbeats are what keep it online.
func (s *Store) TouchRunner(ctx context.Context, name string) error {
	_, err := s.db.Q().ExecContext(ctx, `UPDATE runners SET last_contact=? WHERE name=?`, database.Stamp(s.now()), name)
	return err
}

// ForgetRunner removes a runner from the fleet inside the caller's
// transaction tx. It is no error when there is none: a runner that asks for
// work again comes back.
func (s *Store) ForgetRunner(ctx context.Context, tx database.Querier, name string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM runners WHERE name=?`, name)
	return err
}

// RemoveRunner forgets a runner that has not made contact since onlineSince
// and holds no running job, such as a machine that was taken out of service.
// A runner that asks for work again comes back.
func (s *Store) RemoveRunner(ctx context.Context, name string, onlineSince time.Time) error {
	return s.db.InTx(ctx, func(tx database.Querier) error {
		var contact sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT last_contact FROM runners WHERE name=?`+s.db.ForUpdate(), name).Scan(&contact); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if at := database.ParseTime(contact); at != nil && !at.Before(onlineSince) {
			return ErrRunnerOnline
		}
		running, err := s.runs.RunningOn(ctx, tx, name)
		if err != nil {
			return err
		}
		if running > 0 {
			return ErrRunnerBusy
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM runners WHERE name=?`, name)
		return err
	})
}

// Runners returns every runner, by name.
func (s *Store) Runners(ctx context.Context) ([]Runner, error) {
	rows, err := s.db.Q().QueryContext(ctx, `SELECT name,kind,harnesses,COALESCE(labels,''),slots,last_contact,probed FROM runners ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runners := []Runner{}
	for rows.Next() {
		runner := Runner{Harnesses: []string{}, Labels: []string{}}
		var harnesses, labels string
		var contact sql.NullString
		var probed int
		if err := rows.Scan(&runner.Name, &runner.Kind, &harnesses, &labels, &runner.Slots, &contact, &probed); err != nil {
			return nil, err
		}
		runner.Probed = probed != 0
		if harnesses != "" {
			runner.Harnesses = strings.Split(harnesses, ",")
		}
		if labels != "" {
			runner.Labels = strings.Split(labels, ",")
		}
		if at := database.ParseTime(contact); at != nil {
			runner.LastContact = *at
		}
		runners = append(runners, runner)
	}
	return runners, rows.Err()
}
