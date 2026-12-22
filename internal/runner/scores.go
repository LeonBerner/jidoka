package runner

import (
	"bytes"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// scoreLog looks after every step, so a score names the step that wrote it and
// not a later one.
type scoreLog struct {
	control string
	body    []byte
	score   *runnerv1.Score
	refused string
}

func (l *scoreLog) stepEnded(step string, log *eventLog) {
	body, err := readControlBytes(l.control, runnerv1.ScoreFile, runnerv1.MaxControlFileBytes)
	if err == nil && bytes.Equal(body, l.body) {
		return
	}
	l.body, l.score = body, nil
	var score runnerv1.Score
	if err == nil {
		if len(body) == 0 {
			return
		}
		score, err = runnerv1.ParseScore(step, body)
	}
	if err != nil {
		if reason := err.Error(); reason != l.refused {
			l.refused = reason
			_ = log.appendOutput("stderr", []byte("jidoka: "+reason+"; the run reports no score\n"))
		}
		return
	}
	l.score = &score
}

// The summary is masked before it is cut, so no part of a secret is left at the
// cut.
func (l *scoreLog) report(secrets []string) *runnerv1.Score {
	if l.score == nil {
		return nil
	}
	score := *l.score
	score.Summary = runnerv1.Quote(runnerv1.MaskSecrets(score.Summary, secrets...), runnerv1.MaxScoreSummary-len("…"))
	return &score
}
