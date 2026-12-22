package engine

import (
	"context"
	"errors"
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	scorestore "github.com/LeonBerner/jidoka/internal/scores/store"
)

// keepScore goes before the write that ends the run. After a crash between the
// two, the runner sends the completion again, and the score replaces itself.
func (e *Engine) keepScore(ctx context.Context, scorer jobstore.Job, run runstore.Run, completion runnerv1.Completion) error {
	score := completion.Score
	if e.Scores == nil || score == nil || run.Status != runs.Running || run.CancelRequested {
		return nil
	}
	// Only a job that a merge started has a merged change to score.
	if scorer.Eval || scorer.ParentJobID == "" || scorer.MergeSHA == "" {
		return nil
	}
	scored, err := e.Store.Job(ctx, scorer.ParentJobID)
	if errors.Is(err, jobstore.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	// Whoever reads the scored job's repository reads the summary, so it must
	// not tell of another repository.
	if scored.Repo != scorer.Repo {
		return nil
	}
	err = e.Scores.Put(ctx, scorestore.Score{
		JobID:       scored.ID,
		ScorerJobID: scorer.ID,
		Repo:        scored.Repo,
		Pipeline:    scored.Agent,
		Model:       scorerModel(completion.Stages, score.Step),
		Score:       score.Score,
		Summary:     score.Summary,
		ScoredAt:    e.now(),
	})
	if err != nil {
		return fmt.Errorf("keep the score of job %s: %w", scored.ID, err)
	}
	return nil
}

func scorerModel(stages []runnerv1.StageResult, step string) string {
	for _, stage := range stages {
		if stage.Name == step && len(stage.Agents) > 0 {
			return stage.Agents[len(stage.Agents)-1].Model
		}
	}
	return ""
}
