// Package lessonstore keeps lessons between lessons passes.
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

type Store struct {
	db   *database.DB
	bind func(conn) queries
	pool queries
	now  func() time.Time
}

// The caller opened db and closes it.
func New(db *database.DB) *Store {
	bind := bind(db.Engine())
	return &Store{db: db, bind: bind, pool: bind(db.Pool()), now: time.Now}
}

func (s *Store) SetClock(now func() time.Time) { s.now = now }

type Read struct {
	JobID    string
	MergedAt time.Time
}

func (r Read) key() string { return r.JobID + " " + database.Stamp(r.MergedAt) }

// Unread keeps the order of merged.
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

// since is when the jobs merged, not when a pass read them.
func (s *Store) ReadSince(ctx context.Context, since time.Time) (int, error) {
	rows, err := s.pool.ListReadsSince(ctx, database.Stamp(since))
	return len(rows), err
}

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

// Applying the same plan again changes nothing.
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

func (s *Store) Settle(ctx context.Context, id string, from, to lessons.State) error {
	return s.pool.SettleLesson(ctx, sqlitedb.SettleLessonParams{ID: id, FromState: string(from), State: string(to), UpdatedAt: database.Stamp(s.now())})
}

func evidenceFrom(row sqlitedb.LessonEvidence) lessons.Evidence {
	return lessons.Evidence{
		ID: row.ID, JobID: row.JobID, Repo: row.Repo, PRURL: row.PrUrl, URL: row.Url,
		Author: row.Author, At: stamp(row.At), Kind: lessons.Kind(row.Kind), Quote: row.Quote,
	}
}

func stamp(value string) time.Time {
	if at := database.ParseTime(sql.NullString{String: value, Valid: true}); at != nil {
		return *at
	}
	return time.Time{}
}
