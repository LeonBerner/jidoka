package controlplane

import (
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	scorestore "github.com/LeonBerner/jidoka/internal/scores/store"
)

func (f *fixture) score(t *testing.T, score scorestore.Score) {
	t.Helper()
	if err := f.scores.Put(t.Context(), score); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) listScores(t *testing.T, request *jidokav1.ListScoresRequest) *jidokav1.ListScoresResponse {
	t.Helper()
	response, err := f.insightsClient().ListScores(t.Context(), withToken(connect.NewRequest(request), f.token))
	if err != nil {
		t.Fatal(err)
	}
	return response.Msg
}

func TestListScoresFiltersAndPages(t *testing.T) {
	f := newFixture(t)
	f.assign(t, "scored")
	at := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	newest := scorestore.Score{JobID: "j_1", ScorerJobID: "j_s1", Repo: "owner/repo", Pipeline: "default", Model: "opus", Score: 4, Summary: "Small and tested.", ScoredAt: at}
	older := scorestore.Score{JobID: "j_2", ScorerJobID: "j_s2", Repo: "owner/repo", Pipeline: "docs", Score: 2, Summary: "Misses a case.", ScoredAt: at.Add(-time.Hour)}
	f.score(t, newest)
	f.score(t, older)

	all := f.listScores(t, &jidokav1.ListScoresRequest{})
	if len(all.Scores) != 2 || all.HasMore {
		t.Fatalf("scores = %v", all)
	}
	if got := all.Scores[0]; got.JobId != "j_1" || got.ScorerJobId != "j_s1" || got.Repository != "owner/repo" || got.Pipeline != "default" || got.Model != "opus" || got.Score != 4 || got.Summary != "Small and tested." || !got.ScoredAt.AsTime().Equal(at) {
		t.Fatalf("the newest score = %v", got)
	}
	if page := f.listScores(t, &jidokav1.ListScoresRequest{Limit: 1}); len(page.Scores) != 1 || !page.HasMore {
		t.Fatalf("the first page = %v, want one score and more", page)
	}
	if page := f.listScores(t, &jidokav1.ListScoresRequest{Limit: 1, Offset: 1}); len(page.Scores) != 1 || page.Scores[0].JobId != "j_2" || page.HasMore {
		t.Fatalf("the last page = %v, want j_2 and no more", page)
	}
	for name, request := range map[string]*jidokav1.ListScoresRequest{
		"the pipeline":   {Pipeline: "docs"},
		"until":          {Until: timestamppb.New(at)},
		"the repository": {Repository: "owner/repo", Offset: 1},
	} {
		if got := f.listScores(t, request); len(got.Scores) != 1 || got.Scores[0].JobId != "j_2" {
			t.Errorf("by %s: scores = %v, want j_2", name, got)
		}
	}
	if got := f.listScores(t, &jidokav1.ListScoresRequest{Since: timestamppb.New(at)}); len(got.Scores) != 1 || got.Scores[0].JobId != "j_1" {
		t.Errorf("since: scores = %v, want j_1", got)
	}
	for _, request := range []*jidokav1.ListScoresRequest{{Limit: -1}, {Limit: maxListedScores + 1}, {Offset: -1}} {
		if _, err := f.insightsClient().ListScores(t.Context(), withToken(connect.NewRequest(request), f.token)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%v: err = %v, want invalid_argument", request, err)
		}
	}
}
