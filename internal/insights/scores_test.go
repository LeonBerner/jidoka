package insights

import (
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	scorestore "github.com/LeonBerner/jidoka/internal/scores/store"
)

func TestScoresComeOnlyFromTheRepositoriesTheCallerCanRead(t *testing.T) {
	store := openStore(t)
	for _, repo := range []string{"owner/app", "owner/secret"} {
		if err := store.insights.scores.Put(t.Context(), scorestore.Score{JobID: "j_" + repo, ScorerJobID: "s_" + repo, Repo: repo, Pipeline: "default", Score: 4, ScoredAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	for name, test := range map[string]struct {
		repos jobs.Repos
		limit int
		want  int
		more  bool
	}{
		"every repository":  {jobs.EveryRepo(), 10, 2, false},
		"one repository":    {jobs.OnlyRepos("owner/app"), 10, 1, false},
		"no repository":     {jobs.Repos{}, 10, 0, false},
		"a page that fills": {jobs.EveryRepo(), 2, 2, false},
		"a page with more":  {jobs.EveryRepo(), 1, 1, true},
	} {
		found, more, err := store.insights.Scores(t.Context(), ScoreFilter{Limit: test.limit}, test.repos)
		if err != nil || len(found) != test.want || more != test.more {
			t.Errorf("%s: scores = %+v, more = %v, err = %v, want %d and more %v", name, found, more, err, test.want, test.more)
		}
	}
}
