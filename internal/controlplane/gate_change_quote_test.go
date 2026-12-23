package controlplane

import (
	"strings"
	"testing"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/ship"
)

func TestAQuotedLineHidesItsSecretsAndIsCut(t *testing.T) {
	secret := "ghp_" + strings.Repeat("a1B2", 9)
	change := ship.Change{Uncommitted: []ship.FileChange{{Path: "env.sh", Hunks: []ship.Hunk{{NewStart: 1, Lines: []string{"+export TOKEN=" + secret, "+" + strings.Repeat("x", 2*maxQuotedLine)}}}}}}
	for line, check := range map[int32]func(string) bool{
		1: func(code string) bool { return strings.Contains(code, "export") && !strings.Contains(code, secret) },
		2: func(code string) bool { return len(code) < maxQuotedLine+50 },
	} {
		about, err := lineComment(change, &jidokav1.LineComment{Path: "env.sh", Line: line, Body: "Remove this."})
		if err != nil || !check(about.Code) {
			t.Errorf("line %d = %q, %v", line, about.Code, err)
		}
	}
}
