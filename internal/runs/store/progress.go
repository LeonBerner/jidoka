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

func loadProgress(ctx context.Context, tx database.Querier, runID string) (liveProgress, error) {
	var p liveProgress
	var started sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT step,step_started_at,action,partial FROM run_progress WHERE run=?`, runID).Scan(&p.step, &started, &p.action, &p.partial)
	if err == sql.ErrNoRows {
		return liveProgress{}, nil
	}
	p.stepStartedAt = started.String
	return p, err
}

func saveProgress(ctx context.Context, tx database.Querier, runID string, p liveProgress) error {
	if !p.changed {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO run_progress(run,step,step_started_at,action,partial) VALUES(?,?,?,?,?)
  ON CONFLICT(run) DO UPDATE SET step=excluded.step,step_started_at=excluded.step_started_at,action=excluded.action,partial=excluded.partial`,
		runID, p.step, nullable(p.stepStartedAt), p.action, p.partial)
	return err
}

func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// CurrentStep is the step a running run of the job is on, or empty when no
// run is running or it has not started a step.
func (s *Store) CurrentStep(ctx context.Context, jobID string) (string, error) {
	var step string
	err := s.q().QueryRowContext(ctx, `SELECT p.step FROM runs r JOIN run_progress p ON p.run=r.id WHERE r.job_id=? AND r.status=? ORDER BY r.seq DESC, r.id DESC LIMIT 1`, jobID, runs.Running).Scan(&step)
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
	var p Progress
	var started sql.NullString
	err := s.q().QueryRowContext(ctx, `SELECT step,step_started_at,action FROM run_progress WHERE run=?`, runID).Scan(&p.Step, &started, &p.Action)
	if errors.Is(err, sql.ErrNoRows) {
		return Progress{}, nil
	}
	p.StepStartedAt = database.ParseTime(started)
	return p, err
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
	rows, err := s.q().QueryContext(ctx, `SELECT body FROM run_activity_events WHERE run=? AND (body LIKE '%"step.started"%' OR body LIKE '%"stage.started"%') ORDER BY sequence`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var steps []string
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		var event runnerv1.RunEvent
		if json.Unmarshal([]byte(body), &event) != nil {
			continue
		}
		if name, ok := EventStepName(event); ok {
			steps = append(steps, name)
		}
	}
	return steps, rows.Err()
}

// StepAt returns the step name that was active at sequence atSeq (inclusive),
// or empty when no step had started by then.
func (s *Store) StepAt(ctx context.Context, runID string, atSeq int64) (string, error) {
	if atSeq <= 0 {
		return "", nil
	}
	rows, err := s.q().QueryContext(ctx, `SELECT body FROM run_activity_events WHERE run=? AND sequence<=? AND (body LIKE '%"step.started"%' OR body LIKE '%"stage.started"%') ORDER BY sequence DESC`, runID, atSeq)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return "", err
		}
		var event runnerv1.RunEvent
		if json.Unmarshal([]byte(body), &event) != nil {
			continue
		}
		if name, ok := EventStepName(event); ok {
			return name, nil
		}
	}
	return "", rows.Err()
}
