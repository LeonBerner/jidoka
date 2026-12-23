package jobstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// snapshot is the jobs store's storage, not part of the public event contract in
// api/events/v1.
type snapshot struct {
	Job     sqlitedb.Job          `json:"job"`
	Touches []sqlitedb.HumanTouch `json:"touches"`
}

func takeSnapshot(ctx context.Context, q queries, jobID string) (string, error) {
	snap, err := readSnapshot(ctx, q, jobID)
	if err != nil {
		return "", err
	}
	return snap.encode()
}

func readSnapshot(ctx context.Context, q queries, jobID string) (snapshot, error) {
	row, err := q.GetJob(ctx, jobID)
	if errors.Is(err, sql.ErrNoRows) {
		return snapshot{}, ErrNotFound
	}
	if err != nil {
		return snapshot{}, err
	}
	touches, err := q.ListJobTouches(ctx, jobID)
	if err != nil {
		return snapshot{}, err
	}
	row.Seq = 0
	return snapshot{Job: row, Touches: append([]sqlitedb.HumanTouch{}, touches...)}, nil
}

func (s snapshot) encode() (string, error) {
	encoded, err := json.Marshal(s)
	if err != nil {
		return "", fmt.Errorf("encode job snapshot: %w", err)
	}
	return string(encoded), nil
}
