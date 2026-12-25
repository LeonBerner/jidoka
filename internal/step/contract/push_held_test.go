package contract

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func TestParsePushHeldTakesOnlyWhatJidokaPushWrites(t *testing.T) {
	many, err := json.Marshal(runnerv1.PushHeld{Findings: slices.Repeat([]string{"x"}, runnerv1.MaxPushFindings+1)})
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{``, `{}`, `{"findings":[]}`, `{"findings":[" "]}`, `{"findings":["x"],"by":"me"}`, `{"findings":["x"]} {}`, string(many), `{"findings":["` + strings.Repeat("x", runnerv1.MaxPushFindingBytes+1) + `"]}`} {
		if held, err := ParsePushHeld([]byte(body)); err == nil {
			t.Errorf("ParsePushHeld(%.60s) = %+v", body, held)
		}
	}
}
