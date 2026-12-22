package runnerv1

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	// ScoreFile is where a scorer leaves its score, in the control directory.
	ScoreFile = "score.json"
	// MinScore and MaxScore bound a score. A higher one is better.
	MinScore = 1
	MaxScore = 5
	// MaxScoreSummary caps the bytes of a reported score's summary.
	MaxScoreSummary = 2 << 10
)

// Score is how good a merged change is, as a step of a scorer job said in
// ScoreFile.
type Score struct {
	// Step is the step that wrote the file.
	Step    string `json:"step"`
	Score   int    `json:"score"`
	Summary string `json:"summary"`
}

// ParseScore reads the score.json that step left. The file holds a score and a
// summary, and nothing else.
func ParseScore(step string, body []byte) (Score, error) {
	var file struct {
		Score   *int   `json:"score"`
		Summary string `json:"summary"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return Score{}, fmt.Errorf("%s is not valid: %w", ScoreFile, err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return Score{}, fmt.Errorf("%s must hold one JSON object", ScoreFile)
	}
	if file.Score == nil {
		return Score{}, fmt.Errorf("%s has no score", ScoreFile)
	}
	score := Score{Step: step, Score: *file.Score, Summary: strings.TrimSpace(file.Summary)}
	if err := score.check(); err != nil {
		return Score{}, fmt.Errorf("%s: %w", ScoreFile, err)
	}
	return score, nil
}

func (s Score) check() error {
	if s.Score < MinScore || s.Score > MaxScore {
		return fmt.Errorf("a score is from %d to %d, not %d", MinScore, MaxScore, s.Score)
	}
	if s.Summary == "" {
		return errors.New("a score needs a summary")
	}
	// PostgreSQL stores no NUL in a text.
	if strings.ContainsRune(s.Summary, 0) {
		return errors.New("a score's summary holds a NUL character")
	}
	return nil
}

// Validate reports a score that no runner could send. It names no step, is out
// of range, or has a summary that is empty or larger than MaxScoreSummary.
func (s Score) Validate() error {
	if s.Step == "" {
		return errors.New("a score names no step")
	}
	if len(s.Summary) > MaxScoreSummary {
		return fmt.Errorf("a score's summary is larger than %d bytes", MaxScoreSummary)
	}
	return s.check()
}
