package archtest

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// allowedWords lists where the old names may stay. A migration records what
// the schema was, a design doc records what was planned then, an ADR names
// the code it replaced, and a changelog is a log of the past. Everything else
// says job or pipeline.
var allowedWords = []exemption{
	{path: "internal/database/migrations/*/0000[1-4]_*.sql", why: "a migration is history: it creates the tables under their old names, then renames them"},
	{path: "docs/designs/*.md", why: "design docs are dated records of their time"},
	{path: "docs/adr/0001-modular-monolith.md", line: "`internal/" + banned[0] + "s` owns", why: "the context names the package this ADR splits up"},
	{path: "docs/adr/0001-modular-monolith.md", line: "decided partly in `" + banned[0] + "s`", why: "the context names the package this ADR splits up"},
	{path: "docs/adr/0001-modular-monolith.md", line: "/api/v1/" + banned[0] + "s/", why: "the context names the old route this ADR replaces"},
	{path: "docs/adr/0001-modular-monolith.md", line: "`" + banned[0] + "` and `" + banned[1] + "` are renamed", why: "the consequence says which names the rename retires"},
	{path: "docs/adr/0003-api-contract.md", line: "/api/v1/" + banned[0] + "s/", why: "the context names the old route this ADR replaces"},
	{path: "docs/adr/0004-schema-migrations.md", line: "`internal/" + banned[0] + "s/store.go`", why: "the context names the file the old schema lived in"},
	{path: "GLOSSARY.md", line: `^_Avoid_:`, why: "the glossary lists the words a term replaces"},
	{path: "internal/controlplane/web/src/source-mark.tsx", line: `\bT` + banned[0][1:] + `\b`, why: "lucide-react names its icon for the Jira source after one"},
	{path: "CHANGELOG.md", why: "release-please writes it from past commit titles, which name the rename", standing: true},
}

func TestTheOldNamesStayOutOfTheRepository(t *testing.T) {
	for _, problem := range checkVocabulary(trackedFiles(t), allowedWords) {
		t.Error(problem)
	}
}

// trackedFiles reads each file git tracks, by slash path from the module root.
//
// It also opens the git index. Go caches a passing test keyed on the files the
// test opened, and a file that is added or removed changes the index but
// nothing the test opens otherwise, so without it a cached pass would hide a
// new file with an old name in it.
func trackedFiles(t *testing.T) map[string][]byte {
	t.Helper()
	gitDir := strings.TrimSpace(git(t, "rev-parse", "--absolute-git-dir")) // a file named .git in a worktree
	if _, err := os.ReadFile(filepath.Join(gitDir, "index")); err != nil {
		t.Fatalf("read the git index: %v", err)
	}
	files := map[string][]byte{}
	for _, name := range strings.Split(git(t, "ls-files", "-z"), "\x00") {
		if name == "" {
			continue
		}
		content, err := os.ReadFile("../../" + name)
		if errors.Is(err, fs.ErrNotExist) {
			continue // tracked, but deleted in this working tree
		}
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		files[name] = content
	}
	if len(files) < 100 {
		t.Fatalf("git ls-files found %d files, which means it did not list the repository", len(files))
	}
	return files
}

// git runs git in the module root and returns what it prints.
func git(t *testing.T, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = "../.."
	output, err := command.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			t.Fatalf("git %s: %v\n%s", args[0], err, exitErr.Stderr)
		}
		t.Fatalf("git %s: %v", args[0], err)
	}
	return string(output)
}

func TestVocabularyNamesTheFileAndLineOfAnOldName(t *testing.T) {
	files := map[string][]byte{
		"internal/engine/queue.go": []byte("package engine\n\n// Each " + banned[0] + " waits here.\n"),
		"docs/guide.md":            []byte("Pick a " + strings.ToUpper(banned[1]) + " first.\n"),
	}

	problems := checkVocabulary(files, nil)

	if len(problems) != 2 ||
		!strings.Contains(problems[0], "docs/guide.md:1 says \""+strings.ToUpper(banned[1])+"\"") ||
		!strings.Contains(problems[1], "internal/engine/queue.go:3 says \""+banned[0]+"\"") {
		t.Fatalf("problems = %q, want one naming each file, line and word", problems)
	}
	for _, problem := range problems {
		if !strings.Contains(problem, "job or pipeline") || !strings.Contains(problem, "allowedWords") {
			t.Errorf("problem = %q, want it to say what to write instead and where to add an entry", problem)
		}
	}
}

func TestVocabularyChecksFileNames(t *testing.T) {
	files := map[string][]byte{"internal/web/" + banned[1] + "s.go": []byte("package web\n")}

	problems := checkVocabulary(files, nil)

	if len(problems) != 1 || !strings.HasPrefix(problems[0], "internal/web/"+banned[1]+"s.go says") {
		t.Fatalf("problems = %q, want one naming the file", problems)
	}
}

func TestVocabularyChecksTheNameOfABinaryFile(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', 0}
	files := map[string][]byte{
		"docs/screenshots/new-" + banned[1] + ".png": png,
		"docs/screenshots/new-job.png":               append(png, banned[1]...),
	}

	problems := checkVocabulary(files, nil)

	if len(problems) != 1 || !strings.HasPrefix(problems[0], "docs/screenshots/new-"+banned[1]+".png says") {
		t.Fatalf("problems = %q, want one naming the file whose name is old, and none for the content of a binary file", problems)
	}
}

func TestAnExemptionByPathExcusesTheWholeFile(t *testing.T) {
	files := map[string][]byte{
		"db/migrations/a/00004_x.sql": []byte(banned[0] + " one\n" + banned[1] + " two\n"),
		"db/migrations/a/00005_x.sql": []byte(banned[0] + " three\n"),
	}
	allowed := []exemption{{path: "db/migrations/*/0000[1-4]_*.sql", why: "history"}}

	problems := checkVocabulary(files, allowed)

	if len(problems) != 1 || !strings.HasPrefix(problems[0], "db/migrations/a/00005_x.sql:1") {
		t.Fatalf("problems = %q, want only the file the pattern does not cover", problems)
	}
}

func TestAnExemptionByLineExcusesOnlyTheLinesItMatches(t *testing.T) {
	files := map[string][]byte{"GLOSSARY.md": []byte("_Avoid_: " + banned[0] + "\nA " + banned[0] + " is a job.\n")}
	allowed := []exemption{{path: "GLOSSARY.md", line: `^_Avoid_:`, why: "the glossary lists replaced words"}}

	problems := checkVocabulary(files, allowed)

	if len(problems) != 1 || !strings.HasPrefix(problems[0], "GLOSSARY.md:2 ") {
		t.Fatalf("problems = %q, want only line 2", problems)
	}
}

func TestVocabularyAsksToDeleteAnExemptionOnceItIsFixed(t *testing.T) {
	files := map[string][]byte{"GLOSSARY.md": []byte("_Avoid_: task\n")}
	allowed := []exemption{
		{path: "GLOSSARY.md", line: `^_Avoid_:`, why: "the glossary lists replaced words"},
		{path: "docs/old.md", why: "history"},
		{path: "CHANGELOG.md", why: "a tool writes it", standing: true},
	}

	problems := checkVocabulary(files, allowed)

	if len(problems) != 2 ||
		!strings.Contains(problems[0], "GLOSSARY.md on lines matching ^_Avoid_:") ||
		!strings.Contains(problems[1], "docs/old.md") ||
		!strings.Contains(problems[1], "delete it") {
		t.Fatalf("problems = %q, want one asking to delete each exemption that excuses nothing, and none for the standing one", problems)
	}
}

func TestVocabularySkipsWhatNoOneWritesByHand(t *testing.T) {
	word := banned[0]
	files := map[string][]byte{
		"internal/controlplane/web/dist/assets/app.js":      []byte(word),
		"internal/controlplane/web/node_modules/x/index.js": []byte(word),
		"internal/controlplane/web/src/gen/jobs_pb.ts":      []byte(word),
		"internal/controlplane/web/src/shot.png":            append([]byte{0x89, 'P', 'N', 'G', 0}, word...),
	}

	if problems := checkVocabulary(files, nil); len(problems) != 0 {
		t.Fatalf("problems = %q, want none", problems)
	}
}
