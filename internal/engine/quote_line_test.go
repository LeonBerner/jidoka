package engine

import (
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func TestAQuotedLineHidesItsSecretsAndIsCut(t *testing.T) {
	secret := "ghp_" + strings.Repeat("a1B2", 9)
	change := contract.Change{Uncommitted: []contract.FileChange{{Path: "env.sh", Hunks: []contract.Hunk{{NewStart: 1, Lines: []string{"+export TOKEN=" + secret, "+" + strings.Repeat("x", 2*maxQuotedLine)}}}}}}
	for line, check := range map[int]func(string) bool{
		1: func(code string) bool { return strings.Contains(code, "export") && !strings.Contains(code, secret) },
		2: func(code string) bool { return len(code) < maxQuotedLine+50 },
	} {
		about, err := quoteLine(change, jobs.LineComment{Path: "env.sh", Line: line, Body: "Remove this."})
		if err != nil || !check(about.Code) {
			t.Errorf("line %d = %q, %v", line, about.Code, err)
		}
	}
}
