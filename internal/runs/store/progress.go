package runstore

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/runs/store/internal/sqlitedb"
)

// maxAction bounds the action a running job shows. maxPartial bounds the
// unfinished line kept between output events.
const (
	maxAction  = 200
	maxPartial = 4 << 10
)

// liveProgress is where a running run has got to: the step it is on, when that
// step started, and the last action the step's agent named. partial is the
// step's stdout after its last newline, because an output event ends wherever
// a pipe read ended, not at the end of a line.
type liveProgress struct {
	step, stepStartedAt, action, partial string
	changed                              bool
}

// note moves progress on by one stored event. Only a step's start and its
// stdout can change it.
func (p *liveProgress) note(event runnerv1.RunEvent) {
	switch {
	case event.Type == "step.started":
		p.step, _ = strings.CutPrefix(event.Message, "name=")
		p.stepStartedAt, p.action, p.partial, p.changed = event.Time, "", "", true
	case event.Type == "process.output" && event.Encoding == "base64" && (event.Stream == "" || event.Stream == "stdout"):
		data, err := base64.StdEncoding.DecodeString(event.Data)
		if err != nil {
			return
		}
		text := p.partial + string(data)
		end := strings.LastIndexByte(text, '\n')
		if action := lastAction(text[:end+1]); action != "" {
			p.action = action
		}
		p.partial = text[end+1:]
		if len(p.partial) > maxPartial {
			p.partial = ""
		}
		p.changed = true
	}
}

// lastAction is the last line in text that names an action.
func lastAction(text string) string {
	found := ""
	for _, line := range strings.Split(text, "\n") {
		if text, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), harness.ActionPrefix); ok && utf8.ValidString(text) {
			found = strings.TrimSpace(text)
		}
	}
	if runes := []rune(found); len(runes) > maxAction {
		found = string(runes[:maxAction-1]) + "…"
	}
	return found
}

func loadProgress(ctx context.Context, q queries, runID string) (liveProgress, error) {
	row, err := q.GetProgress(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		return liveProgress{}, nil
	}
	return liveProgress{step: row.Step, stepStartedAt: row.StepStartedAt.String, action: row.Action, partial: row.Partial}, err
}

func saveProgress(ctx context.Context, q queries, runID string, p liveProgress) error {
	if !p.changed {
		return nil
	}
	return q.UpsertProgress(ctx, sqlitedb.UpsertProgressParams{
		Run:           runID,
		Step:          p.step,
		StepStartedAt: sql.NullString{String: p.stepStartedAt, Valid: p.stepStartedAt != ""},
		Action:        p.action,
		Partial:       p.partial,
	})
}

// CurrentStep is the step a running run of the job is on, or empty when no
// run is running or it has not started a step.
func (s *Store) CurrentStep(ctx context.Context, jobID string) (string, error) {
	step, err := s.pool.GetCurrentStep(ctx, sqlitedb.GetCurrentStepParams{JobID: jobID, Status: string(runs.Running)})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return step, err
}

// Progress is where a run is (or got to): the current or last step name,
// when that step started, and the latest action line its agent reported.
type Progress struct {
	Step          string
	StepStartedAt *time.Time
	Action        string
}

// Progress returns the recorded progress of a run, or the zero value when
// none has been recorded yet.
func (s *Store) Progress(ctx context.Context, runID string) (Progress, error) {
	row, err := s.pool.GetProgress(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		return Progress{}, nil
	}
	return Progress{Step: row.Step, StepStartedAt: database.ParseTime(row.StepStartedAt), Action: row.Action}, err
}

// EventStepName extracts the step name from a step.started or legacy
// stage.started run event.
func EventStepName(event runnerv1.RunEvent) (string, bool) {
	switch event.Type {
	case "step.started":
		if name, ok := strings.CutPrefix(event.Message, "name="); ok && name != "" {
			return name, true
		}
		return "step", true
	case "stage.started":
		rest, ok := strings.CutPrefix(event.Message, "name=")
		if !ok {
			return "stage", true
		}
		if idx := strings.LastIndex(rest, " kind="); idx >= 0 {
			rest = rest[:idx]
		}
		if rest == "" {
			return "stage", true
		}
		return rest, true
	default:
		return "", false
	}
}

// StartedSteps returns the names of the steps that have started in a run,
// in order.
func (s *Store) StartedSteps(ctx context.Context, runID string) ([]string, error) {
	bodies, err := s.pool.ListStepEvents(ctx, runID)
	if err != nil {
		return nil, err
	}
	var steps []string
	for _, body := range bodies {
		var event runnerv1.RunEvent
		if json.Unmarshal([]byte(body), &event) != nil {
			continue
		}
		if name, ok := EventStepName(event); ok {
			steps = append(steps, name)
		}
	}
	return steps, nil
}

// StepAt returns the step name that was active at sequence atSeq (inclusive),
// or empty when no step had started by then.
func (s *Store) StepAt(ctx context.Context, runID string, atSeq int64) (string, error) {
	if atSeq <= 0 {
		return "", nil
	}
	bodies, err := s.pool.ListStepEventsUpTo(ctx, sqlitedb.ListStepEventsUpToParams{Run: runID, UpTo: atSeq})
	if err != nil {
		return "", err
	}
	for _, body := range bodies {
		var event runnerv1.RunEvent
		if json.Unmarshal([]byte(body), &event) != nil {
			continue
		}
		if name, ok := EventStepName(event); ok {
			return name, nil
		}
	}
	return "", nil
}
