package scorestore

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/database/databasetest"
)

var now = time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)

func scored(job int, repo, pipeline string) Score {
	return Score{
		JobID: fmt.Sprintf("j_%d", job), ScorerJobID: fmt.Sprintf("j_scorer_%d", job), Repo: repo, Pipeline: pipeline,
		Model: "opus", Score: 4, Summary: "Small and tested.", ScoredAt: now.Add(-time.Duration(job) * time.Hour),
	}
}

func put(t *testing.T, store *Store, scores ...Score) {
	t.Helper()
	for _, score := range scores {
		if err := store.Put(t.Context(), score); err != nil {
			t.Fatal(err)
		}
	}
}

func TestListFiltersByRepositoryPipelineAndTime(t *testing.T) {
	store := New(databasetest.Open(t))
	app, docs, old, secret := scored(1, "owner/app", "default"), scored(2, "owner/app", "docs"), scored(30, "owner/app", "default"), scored(3, "owner/secret", "default")
	app.Model = ""
	put(t, store, old, app, secret, docs)

	open := []string{"owner/app"}
	for name, test := range map[string]struct {
		filter Filter
		want   []Score
	}{
		"every repository, newest first": {Filter{EveryRepo: true}, []Score{app, docs, secret, old}},
		"one repository":                 {Filter{Repos: open}, []Score{app, docs, old}},
		"no repository":                  {Filter{}, []Score{}},
		"one pipeline":                   {Filter{Repos: open, Pipeline: "docs"}, []Score{docs}},
		"since, with a score at it":      {Filter{Repos: open, Since: docs.ScoredAt}, []Score{app, docs}},
		"until, without a score at it":   {Filter{Repos: open, Until: docs.ScoredAt}, []Score{old}},
		"a page":                         {Filter{EveryRepo: true, Limit: 2, Offset: 1}, []Score{docs, secret}},
	} {
		if test.filter.Limit == 0 {
			test.filter.Limit = 10
		}
		got, err := store.List(t.Context(), test.filter)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s = %+v, want %+v", name, got, test.want)
		}
	}
}

func TestASecondScoreFromOneScorerJobReplacesTheFirst(t *testing.T) {
	store := New(databasetest.Open(t))
	first := scored(1, "owner/app", "default")
	again, other := first, first
	again.Score, again.Summary, again.ScoredAt = 2, "Misses a case.", now
	other.ScorerJobID = "j_other"
	put(t, store, first, first, again, other)
	got, err := store.List(t.Context(), Filter{EveryRepo: true, Limit: 10})
	if err != nil || !slices.Equal(got, []Score{again, other}) {
		t.Fatalf("scores = %+v, err = %v, want %+v", got, err, []Score{again, other})
	}
}
