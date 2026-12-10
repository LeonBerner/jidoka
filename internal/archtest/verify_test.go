package archtest

import (
	"slices"
	"strings"
	"testing"
)

func TestEveryFormalCheckCoversCodeThatExists(t *testing.T) {
	for _, problem := range checkFormalChecks(trackedFiles(t)) {
		t.Error(problem)
	}
}

func TestCheckFormalChecks(t *testing.T) {
	// skill is a check's SKILL.md that covers covers. ship.ParseFormalCheck's own tests hold
	// every rule of the front matter, so only the name and covers vary here.
	skill := func(name, covers string) []byte {
		return []byte("---\nname: " + name + "\ndescription: Use when changing the outbox.\ntool: tlc\ncommand: just verify-" + name +
			"\ncovers: " + covers + "\nsync_commit: 4f2c9e1\n---\nProperty: a row is never lost.\n")
	}
	files := map[string][]byte{
		"internal/a/outbox.go": []byte("package a\n\ntype Store struct{}\n\nfunc (s *Store) claim() {}\n\nconst hold, wait = 1, 2\n"),
		"internal/a/notes.md":  []byte("# Notes\n"),
		"internal/b/b.go":      []byte("package b\n"),
		".jidoka/verify/good/SKILL.md": skill("good", "[internal/a/outbox.go, internal/a/outbox.go#Store.claim, internal/a/outbox.go#claim,"+
			" internal/a/outbox.go#Store, internal/a/outbox.go#wait, internal/b/, internal/a/notes.md]"),
		".jidoka/verify/good/Model.tla":        []byte("---- MODULE Model ----\n====\n"),
		".jidoka/verify/renamed/SKILL.md":      skill("other", "[internal/a/outbox.go]"),
		".jidoka/verify/stale/SKILL.md":        skill("stale", "[internal/a/gone.go, internal/a/outbox.go#send, internal/a/outbox.go#Other.claim, internal/a/notes.md#Notes, internal/c]"),
		".jidoka/verify/noskill/model.tla":     []byte("---- MODULE M ----\n====\n"),
		".jidoka/verify/README.md":             []byte("Not a check.\n"),
		".jidoka/merge-policy.md":              []byte("Not a check.\n"),
		"internal/a/.jidoka/verify/x/SKILL.md": []byte("Not under the root.\n"),
	}
	want := []string{
		".jidoka/verify/noskill has no SKILL.md",
		`.jidoka/verify/renamed/SKILL.md: front matter names the check "other"`,
		".jidoka/verify/stale/SKILL.md covers internal/a/gone.go: git does not track it",
		".jidoka/verify/stale/SKILL.md covers internal/a/outbox.go#send: internal/a/outbox.go declares no send",
		".jidoka/verify/stale/SKILL.md covers internal/a/outbox.go#Other.claim: internal/a/outbox.go declares no Other.claim",
		".jidoka/verify/stale/SKILL.md covers internal/a/notes.md#Notes: only a Go file has declarations",
		".jidoka/verify/stale/SKILL.md covers internal/c: git does not track it",
	}
	problems := checkFormalChecks(files)
	for _, w := range want {
		if !slices.ContainsFunc(problems, func(p string) bool { return strings.HasPrefix(p, w) }) {
			t.Errorf("no problem starts with %q in %q", w, problems)
		}
	}
	if len(problems) != len(want) {
		t.Errorf("want %d problems, got %q", len(want), problems)
	}
}
