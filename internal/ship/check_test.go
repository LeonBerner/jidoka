package ship

import (
	"reflect"
	"strings"
	"testing"
)

// outboxCheck is the formal check the issue that added the format gives as its
// example.
const outboxCheck = `---
name: outbox-delivery
description: Use when changing how outbox rows are claimed, sent or marked.
tool: tlc
command: just verify-outbox
covers:
  - internal/engine/outbox.go
  - internal/jobs/store/outbox.go#claim
sync_commit: 4f2c9e1
---
Property: a row written in a committed transaction is eventually sent at least once.
Harm if broken: a webhook or tracker update is silently lost.
`

func TestParseFormalCheckReadsTheFrontMatter(t *testing.T) {
	check, err := ParseFormalCheck("outbox-delivery", outboxCheck)
	if err != nil {
		t.Fatal(err)
	}
	want := FormalCheck{
		Name:        "outbox-delivery",
		Description: "Use when changing how outbox rows are claimed, sent or marked.",
		Tool:        "tlc",
		Command:     "just verify-outbox",
		Covers: []Cover{
			{Path: "internal/engine/outbox.go"},
			{Path: "internal/jobs/store/outbox.go", Symbol: "claim"},
		},
		SyncCommit: "4f2c9e1",
	}
	if !reflect.DeepEqual(check, want) {
		t.Fatalf("check = %+v, want %+v", check, want)
	}
}

// A commit of digits only reads as a number in YAML, and it is still a commit.
func TestParseFormalCheckTakesACommitOfDigitsOnly(t *testing.T) {
	check, err := ParseFormalCheck("outbox-delivery", strings.Replace(outboxCheck, "sync_commit: 4f2c9e1", "sync_commit: 1234567", 1))
	if err != nil || check.SyncCommit != "1234567" {
		t.Fatalf("check = %+v, err = %v", check, err)
	}
}

func TestParseFormalCheckNamesWhatIsMissingOrWrong(t *testing.T) {
	for _, test := range []struct {
		name, folder, from, to, want string
	}{
		{"no front matter", "outbox-delivery", "---\nname", "name", "has no front matter"},
		{"another folder", "leases", "", "", `names the check "outbox-delivery": give it the name of its folder, leases`},
		{"no description", "outbox-delivery", "description: Use when changing how outbox rows are claimed, sent or marked.\n", "", "has no description"},
		{"no tool", "outbox-delivery", "tool: tlc\n", "", "has no tool"},
		{"no command", "outbox-delivery", "command: just verify-outbox\n", "", "has no command"},
		{"no covers", "outbox-delivery", "covers:\n  - internal/engine/outbox.go\n  - internal/jobs/store/outbox.go#claim\n", "", "has no covers"},
		{"no sync commit", "outbox-delivery", "sync_commit: 4f2c9e1\n", "", `has sync_commit ""`},
		{"a branch for a commit", "outbox-delivery", "sync_commit: 4f2c9e1", "sync_commit: main", `has sync_commit "main"`},
		{"a path outside the repository", "outbox-delivery", "internal/engine/outbox.go\n", "../outbox.go\n", `covers "../outbox.go"`},
		{"an absolute path", "outbox-delivery", "internal/engine/outbox.go\n", "/internal/engine/outbox.go\n", `covers "/internal/engine/outbox.go"`},
		{"the whole repository", "outbox-delivery", "internal/engine/outbox.go\n", ".\n", `covers "."`},
		{"an unclean path", "outbox-delivery", "internal/engine/outbox.go\n", "internal/../engine/outbox.go\n", `covers "internal/../engine/outbox.go"`},
		{"an empty symbol", "outbox-delivery", "outbox.go#claim", "outbox.go#", `covers "internal/jobs/store/outbox.go#"`},
		{"a symbol that is no name", "outbox-delivery", "outbox.go#claim", "outbox.go#claim()", `covers "internal/jobs/store/outbox.go#claim()"`},
		{"not YAML", "outbox-delivery", "tool: tlc", "tool: [tlc", "front matter:"},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := outboxCheck
			if test.from != "" {
				body = strings.Replace(body, test.from, test.to, 1)
			}
			_, err := ParseFormalCheck(test.folder, body)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want it to say %q", err, test.want)
			}
		})
	}
}

func TestParseFormalCheckTakesAFolderAndAMethod(t *testing.T) {
	body := strings.Replace(outboxCheck, "  - internal/engine/outbox.go\n", "  - internal/engine/\n  - internal/engine/outbox.go#Outbox.deliver\n", 1)
	check, err := ParseFormalCheck("outbox-delivery", body)
	if err != nil {
		t.Fatal(err)
	}
	want := []Cover{
		{Path: "internal/engine"},
		{Path: "internal/engine/outbox.go", Symbol: "Outbox.deliver"},
		{Path: "internal/jobs/store/outbox.go", Symbol: "claim"},
	}
	if !reflect.DeepEqual(check.Covers, want) {
		t.Fatalf("covers = %+v, want %+v", check.Covers, want)
	}
}
