package insights

import (
	"context"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	scorestore "github.com/LeonBerner/jidoka/internal/scores/store"
)

type ScoreFilter struct {
	Pipeline string
	// A score at Since is in, and one at Until is out. A zero time sets no bound.
	Since, Until  time.Time
	Limit, Offset int
}

// Scores returns the newest scores first, and whether more follow.
func (in *Insights) Scores(ctx context.Context, filter ScoreFilter, repos jobs.Repos) ([]scorestore.Score, bool, error) {
	found, err := in.scores.List(ctx, scorestore.Filter{
		Repos: repos.Names(), EveryRepo: repos.Every(), Pipeline: filter.Pipeline,
		Since: filter.Since, Until: filter.Until, Limit: filter.Limit + 1, Offset: filter.Offset,
	})
	if err != nil {
		return nil, false, err
	}
	if len(found) > filter.Limit {
		return found[:filter.Limit], true, nil
	}
	return found, false, nil
}
