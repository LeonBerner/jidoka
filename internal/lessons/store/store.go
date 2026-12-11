// Package lessonstore keeps lessons between lessons passes: the evidence each
// pass read, the lessons a pass put it in, and which merged jobs were read. It
// owns the lessons, lesson_evidence and lesson_reads tables, and records what
// lessons.Plan decides without deciding anything itself.
package lessonstore

import (
	"context"
	"database/sql"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/lessons"
	"github.com/LeonBerner/jidoka/internal/lessons/store/internal/postgresdb"
	"github.com/LeonBerner/jidoka/internal/lessons/store/internal/sqlitedb"
)

// The statements are written once in queries/shared.sql and generated for
// each engine by sqlc. postgresdb aliases sqlitedb's types, so one interface
// fits both.
type (
	queries = sqlitedb.Querier
	conn    = sqlitedb.DBTX
)

func bind(engine database.Engine) func(conn) queries {
	if engine == database.Postgres {
		return func(c conn) queries { return postgresdb.New(c) }
	}
	return func(c conn) queries { return sqlitedb.New(c) }
}

// Store keeps the lessons.
type Store struct {
	db   *database.DB
	bind func(conn) queries
	pool queries
	now  func() time.Time
}

// New returns the store of the lessons in db. The caller opened db and closes
// it.
func New(db *database.DB) *Store {
	bind := bind(db.Engine())
	return &Store{db: db, bind: bind, pool: bind(db.Pool()), now: time.Now}
}

// SetClock replaces the store's clock. Tests use it.
func (s *Store) SetClock(now func() time.Time) { s.now = now }

// Read is one merged job a pass reads, named by when it merged, so a job run
// again that merges again is read again.
type Read struct {
	JobID    string
	MergedAt time.Time
}

func (r Read) key() string { return r.JobID + " " + database.Stamp(r.MergedAt) }

// Unread returns those of merged that no pass has read, in their order.
func (s *Store) Unread(ctx context.Context, merged []Read) ([]Read, error) {
	if len(merged) == 0 {
		return nil, nil
	}
	oldest := merged[0].MergedAt
	for _, read := range merged {
		if read.MergedAt.Before(oldest) {
			oldest = read.MergedAt
		}
	}
	rows, err := s.pool.ListReadsSince(ctx, database.Stamp(oldest))
	if err != nil {
		return nil, err
	}
	done := map[string]bool{}
	for _, row := range rows {
		done[row.JobID+" "+row.MergedAt] = true
	}
	var unread []Read
	for _, read := range merged {
		if !done[read.key()] {
			unread = append(unread, read)
		}
	}
	return unread, nil
}

// ReadSince counts the merged jobs passes have read that merged at or after
// since.
func (s *Store) ReadSince(ctx context.Context, since time.Time) (int, error) {
	rows, err := s.pool.ListReadsSince(ctx, database.Stamp(since))
	return len(rows), err
}

// Keep stores the evidence read from one merged job and marks the job read,
// in one transaction. Evidence read before stays as it was, in its lesson.
func (s *Store) Keep(ctx context.Context, read Read, evidence []lessons.Evidence) error {
	return s.db.InTx(ctx, func(tx *sql.Tx) error {
		q := s.bind(tx)
		for _, each := range evidence {
			err := q.AddEvidence(ctx, sqlitedb.AddEvidenceParams{
				ID: each.ID, JobID: each.JobID, Repo: each.Repo, Kind: string(each.Kind), Author: each.Author,
				Url: each.URL, PrUrl: each.PRURL, Quote: each.Quote, At: database.Stamp(each.At),
			})
			if err != nil {
				return err
			}
		}
		return q.AddRead(ctx, sqlitedb.AddReadParams{JobID: read.JobID, MergedAt: database.Stamp(read.MergedAt), ReadAt: database.Stamp(s.now())})
	})
}

// Input is what the next pass starts from: the evidence no lesson holds,
// from since on, and the candidates and rejected lessons with all their
// evidence.
func (s *Store) Input(ctx context.Context, since time.Time) ([]lessons.Evidence, []lessons.Lesson, error) {
	rows, err := s.pool.ListFreeEvidence(ctx, database.Stamp(since))
	if err != nil {
		return nil, nil, err
	}
	free := make([]lessons.Evidence, len(rows))
	for i, row := range rows {
		free[i] = evidenceFrom(row)
	}
	var held []lessons.Lesson
	for _, state := range []lessons.State{lessons.Candidate, lessons.Rejected} {
		found, err := s.Lessons(ctx, state)
		if err != nil {
			return nil, nil, err
		}
		held = append(held, found...)
	}
	return free, held, nil
}

// Lessons lists the lessons in a state, by ID, with their evidence oldest
// first.
func (s *Store) Lessons(ctx context.Context, state lessons.State) ([]lessons.Lesson, error) {
	rows, err := s.pool.ListLessons(ctx, string(state))
	if err != nil {
		return nil, err
	}
	evidence, err := s.pool.ListLessonEvidence(ctx, string(state))
	if err != nil {
		return nil, err
	}
	byLesson := map[string][]lessons.Evidence{}
	for _, row := range evidence {
		byLesson[row.LessonID] = append(byLesson[row.LessonID], evidenceFrom(row))
	}
	found := make([]lessons.Lesson, len(rows))
	for i, row := range rows {
		found[i] = lessons.Lesson{
			ID:             row.ID,
			Statement:      row.Statement,
			Change:         lessons.Change(row.Change),
			State:          lessons.State(row.State),
			Scope:          row.Scope,
			Evidence:       byLesson[row.ID],
			ProposedIn:     row.ProposedIn,
			ProposedJobs:   int(row.ProposedJobs),
			LastEvidenceAt: stamp(row.LastEvidenceAt),
		}
	}
	return found, nil
}

// Apply records what a pass decided, in one transaction: each lesson the
// plan changed, in its state, holding its evidence. Applying the same plan
// again changes nothing.
func (s *Store) Apply(ctx context.Context, plan lessons.PassPlan) error {
	now := database.Stamp(s.now())
	return s.db.InTx(ctx, func(tx *sql.Tx) error {
		q := s.bind(tx)
		for _, lesson := range plan.Lessons {
			err := q.PutLesson(ctx, sqlitedb.PutLessonParams{
				ID: lesson.ID, Statement: lesson.Statement, Change: string(lesson.Change), State: string(lesson.State), Scope: lesson.Scope,
				ProposedIn: lesson.ProposedIn, ProposedJobs: int64(lesson.ProposedJobs), LastEvidenceAt: database.Stamp(lesson.LastEvidenceAt), UpdatedAt: now,
			})
			if err != nil {
				return err
			}
			for _, each := range lesson.Evidence {
				err := q.PutEvidence(ctx, sqlitedb.PutEvidenceParams{
					ID: each.ID, LessonID: lesson.ID, JobID: each.JobID, Repo: each.Repo, Kind: string(each.Kind), Author: each.Author,
					Url: each.URL, PrUrl: each.PRURL, Quote: each.Quote, At: database.Stamp(each.At),
				})
				if err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// Settle moves a lesson to state to, only while it is still in from.
func (s *Store) Settle(ctx context.Context, id string, from, to lessons.State) error {
	return s.pool.SettleLesson(ctx, sqlitedb.SettleLessonParams{ID: id, FromState: string(from), State: string(to), UpdatedAt: database.Stamp(s.now())})
}

func evidenceFrom(row sqlitedb.LessonEvidence) lessons.Evidence {
	return lessons.Evidence{
		ID: row.ID, JobID: row.JobID, Repo: row.Repo, PRURL: row.PrUrl, URL: row.Url,
		Author: row.Author, At: stamp(row.At), Kind: lessons.Kind(row.Kind), Quote: row.Quote,
	}
}

// stamp reads a time stored by database.Stamp in a column that is never
// NULL.
func stamp(value string) time.Time {
	if at := database.ParseTime(sql.NullString{String: value, Valid: true}); at != nil {
		return *at
	}
	return time.Time{}
}
