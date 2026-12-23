package controlplane

import (
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/database"
)

func TestEachRoleParsesFromItsName(t *testing.T) {
	for _, name := range strings.Split(Roles(), "|") {
		role, err := ParseRole(name)
		if err != nil || role.String() != name {
			t.Fatalf("ParseRole(%q) = (%v, %v)", name, role, err)
		}
	}
	if _, err := ParseRole("worker"); err == nil {
		t.Fatal("ParseRole(worker) = nil error")
	}
}

func TestChangesSurviveTheChannelInPayloadsThatFit(t *testing.T) {
	var sent []change
	for i := range 2000 {
		sent = append(sent, change{job: "job_" + strings.Repeat("x", i%7), run: map[bool]string{true: "run_1"}[i%2 == 0], output: i%3 == 0})
	}
	payloads := encodeChanges("cp_1", sent)
	if len(payloads) < 2 {
		t.Fatalf("%d changes fit in %d payload, want them split", len(sent), len(payloads))
	}
	var heard []change
	for _, payload := range payloads {
		if len(payload) > database.MaxPayload {
			t.Fatalf("a payload is %d bytes, more than %d", len(payload), database.MaxPayload)
		}
		from, changes, ok := decodeChanges(payload)
		if !ok || from != "cp_1" {
			t.Fatalf("decodeChanges = (%q, %v)", from, ok)
		}
		heard = append(heard, changes...)
	}
	if !slices.Equal(heard, sent) {
		t.Fatal("the changes heard differ from those sent")
	}
	for _, bad := range []string{"cp_1", "cp_1\njob\trun", "cp_1\n\trun\t", "cp_1\njob\trun\tlater"} {
		if _, _, ok := decodeChanges(bad); ok {
			t.Errorf("decodeChanges(%q) parsed", bad)
		}
	}
}
