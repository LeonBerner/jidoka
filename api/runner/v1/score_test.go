package runnerv1

import (
	"strings"
	"testing"
)

func TestParseScoreReadsOnlyAScoreFromOneToFiveWithASummary(t *testing.T) {
	for _, body := range []string{`{"score":1,"summary":"Breaks the build."}`, `{"score":5,"summary":" Small and tested.\n"}`} {
		score, err := ParseScore("score", []byte(body))
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		if score.Step != "score" || score.Summary != strings.TrimSpace(score.Summary) || score.Validate() != nil {
			t.Errorf("%s = %+v", body, score)
		}
	}
	for name, body := range map[string]string{
		"below the range":    `{"score":0,"summary":"S"}`,
		"above the range":    `{"score":6,"summary":"S"}`,
		"a fraction":         `{"score":4.5,"summary":"S"}`,
		"a word":             `{"score":"4","summary":"S"}`,
		"no score":           `{"summary":"S"}`,
		"no summary":         `{"score":4}`,
		"an empty summary":   `{"score":4,"summary":" \n"}`,
		"a NUL character":    `{"score":4,"summary":"a\u0000b"}`,
		"an unknown field":   `{"score":4,"summary":"S","step":"forged"}`,
		"two objects":        `{"score":4,"summary":"S"}{"score":5,"summary":"S"}`,
		"text after it":      `{"score":4,"summary":"S"} done`,
		"a list":             `[4]`,
		"text and no object": `4 out of 5`,
	} {
		if score, err := ParseScore("score", []byte(body)); err == nil || !strings.Contains(err.Error(), ScoreFile) {
			t.Errorf("%s: score = %+v, err = %v, want an error that names %s", name, score, err, ScoreFile)
		}
	}
}

func TestAScoreThatNoRunnerCouldSendIsNotValid(t *testing.T) {
	for name, score := range map[string]Score{
		"no step":            {Score: 4, Summary: "S"},
		"below the range":    {Step: "score", Summary: "S"},
		"above the range":    {Step: "score", Score: 6, Summary: "S"},
		"no summary":         {Step: "score", Score: 4},
		"a NUL character":    {Step: "score", Score: 4, Summary: "a\x00b"},
		"a summary too long": {Step: "score", Score: 4, Summary: strings.Repeat("a", MaxScoreSummary+1)},
	} {
		if score.Validate() == nil {
			t.Errorf("%s: %+v is valid", name, score)
		}
	}
}
