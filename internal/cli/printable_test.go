package cli

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestPrintJSONKeepsTheValueAndNeverPrintsAControlCharacter(t *testing.T) {
	const value = "a\r\n\tb \x1b[2J \x7f \u009b \u202e \U000e0001 <b> Größe 日本"
	var out bytes.Buffer
	if err := printJSON(&out, []string{value}); err != nil {
		t.Fatal(err)
	}
	requireNoControls(t, out.String())
	var read []string
	if err := json.Unmarshal(out.Bytes(), &read); err != nil || len(read) != 1 || read[0] != value {
		t.Errorf("a program reads %q (%v) from %s, want %q", read, err, out.String(), value)
	}
}
