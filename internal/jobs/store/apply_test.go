package jobstore

import (
	"context"

	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
)

func (s *Store) apply(ctx context.Context, jobID string, event jobs.Event) (record.Job, bool, error) {
	return s.applyAt(ctx, jobID, event, s.now())
}
