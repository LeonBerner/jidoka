package jobstore

import (
	"context"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

func (s *Store) apply(ctx context.Context, jobID string, event jobs.Event) (Job, bool, error) {
	return s.applyAt(ctx, jobID, event, s.now())
}
