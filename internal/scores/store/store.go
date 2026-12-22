// Package scorestore keeps the scores that scorer jobs gave merged changes.
package scorestore

import (
	"context"
	"encoding/json"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/scores/store/internal/postgresdb"
	"github.com/LeonBerner/jidoka/internal/scores/store/internal/sqlitedb"
)

type Score struct {
	// JobID is the scored job, and ScorerJobID the job that scored it.
	JobID       string
	ScorerJobID string
	Repo        string
	// Pipeline is the scored job's.
	Pipeline string
	// Model is the scorer's. It is empty when its harness chose.
	Model    string
	Score    int
	Summary  string
	ScoredAt time.Time
}

type Filter struct {
	// Repos counts unless EveryRepo is set.
	Repos     []string
	EveryRepo bool
	Pipeline  string
	// A score at Since is in, and one at Until is out. A zero time sets no bound.
	Since, Until  time.Time
	Limit, Offset int
}

type Store struct{ pool sqlitedb.Querier }

// The caller opened db and closes it.
func New(db *database.DB) *Store {
	if db.Engine() == database.Postgres {
		return &Store{pool: postgresdb.New(db.Pool())}
	}
	return &Store{pool: sqlitedb.New(db.Pool())}
}

// Put replaces an earlier score from the same scorer job.
func (s *Store) Put(ctx context.Context, score Score) error {
	return s.pool.PutScore(ctx, sqlitedb.PutScoreParams{
		ScorerJobID: score.ScorerJobID, JobID: score.JobID, Repo: score.Repo, Pipeline: score.Pipeline, Model: score.Model,
		Score: int64(score.Score), Summary: score.Summary, ScoredAt: database.Stamp(score.ScoredAt),
	})
}

// List returns the newest scores first.
func (s *Store) List(ctx context.Context, filter Filter) ([]Score, error) {
	repos, err := json.Marshal(append([]string{}, filter.Repos...))
	if err != nil {
		return nil, err
	}
	params := sqlitedb.ListScoresParams{
		Repos: string(repos), Pipeline: filter.Pipeline, Since: bound(filter.Since), Until: bound(filter.Until),
		PageLimit: int64(filter.Limit), PageOffset: int64(filter.Offset),
	}
	if filter.EveryRepo {
		params.EveryRepo = 1
	}
	rows, err := s.pool.ListScores(ctx, params)
	if err != nil {
		return nil, err
	}
	found := make([]Score, len(rows))
	for i, row := range rows {
		at, err := time.Parse(time.RFC3339Nano, row.ScoredAt)
		if err != nil {
			return nil, err
		}
		found[i] = Score{
			JobID: row.JobID, ScorerJobID: row.ScorerJobID, Repo: row.Repo, Pipeline: row.Pipeline, Model: row.Model,
			Score: int(row.Score), Summary: row.Summary, ScoredAt: at,
		}
	}
	return found, nil
}

func bound(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return database.Stamp(at)
}
