package archtest

import (
	"bytes"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
)

// banned are the names a job and a pipeline used to have. They are spelled in
// halves so that this package does not trip the rule it holds.
var banned = []string{"tick" + "et", "pre" + "set"}

var bannedPattern = regexp.MustCompile("(?i)" + strings.Join(banned, "|"))

// An exemption excuses a banned word where the old name is history or a name
// someone else owns. It covers every hit in the files path matches, or only the
// hits on lines line matches. Path is a path.Match pattern on the slash path
// from the repository root. A file whose name holds a banned word counts as a
// hit on a line of its path. Keep line patterns narrow.
//
// The check reports an exemption that excuses nothing, so the list only
// shrinks. It does not report a standing exemption: a tool writes its file, so
// the file can fill with the old names between releases.
type exemption struct {
	path     string
	line     string
	why      string
	standing bool
}

// A hit is one line, or one file name, that holds a banned word.
type hit struct {
	path string
	line int // 0 for a file name
	word string
	text string
}

// skipped reports a path no one writes by hand: version control, installed
// packages, build output and generated code.
func skipped(file string) bool {
	segments := strings.Split(file, "/")
	for i, segment := range segments {
		switch {
		case segment == ".git", segment == "node_modules", segment == "dist":
			return true
		case segment == "src" && i+1 < len(segments) && segments[i+1] == "gen":
			return true
		}
	}
	return false
}

// isBinary uses the rule git uses: a NUL byte in the first 8000 bytes.
func isBinary(content []byte) bool {
	return bytes.IndexByte(content[:min(len(content), 8000)], 0) >= 0
}

// checkVocabulary returns what is wrong with files, the content of each file by
// path. It returns each banned word that no exemption excuses, then each
// exemption that excuses nothing. An exemption excuses a hit by the first
// match, so one that repeats an earlier one is reported.
func checkVocabulary(files map[string][]byte, allowed []exemption) []string {
	patterns := make([]*regexp.Regexp, len(allowed))
	for i, e := range allowed {
		if e.line != "" {
			patterns[i] = regexp.MustCompile(e.line)
		}
	}
	used := make([]bool, len(allowed))
	excused := func(h hit) bool {
		for i, e := range allowed {
			if ok, _ := path.Match(e.path, h.path); !ok {
				continue
			}
			if patterns[i] != nil && !patterns[i].MatchString(h.text) {
				continue
			}
			used[i] = true
			return true
		}
		return false
	}

	paths := make([]string, 0, len(files))
	for file := range files {
		paths = append(paths, file)
	}
	sort.Strings(paths)
	var hits []hit
	for _, file := range paths {
		if skipped(file) {
			continue
		}
		if word := bannedPattern.FindString(file); word != "" {
			hits = append(hits, hit{path: file, word: word, text: file})
		}
		if isBinary(files[file]) {
			continue
		}
		for i, text := range strings.Split(string(files[file]), "\n") {
			if word := bannedPattern.FindString(text); word != "" {
				hits = append(hits, hit{path: file, line: i + 1, word: word, text: strings.TrimSpace(text)})
			}
		}
	}

	var problems []string
	for _, h := range hits {
		if excused(h) {
			continue
		}
		where := h.path
		if h.line > 0 {
			where = fmt.Sprintf("%s:%d", h.path, h.line)
		}
		problems = append(problems, fmt.Sprintf("%s says %q (%s). Say job or pipeline, or add an entry with its reason to allowedWords in internal/archtest/vocabulary_test.go", where, h.word, abbreviate(h.text)))
	}
	for i, e := range allowed {
		if used[i] || e.standing {
			continue
		}
		scope := e.path
		if e.line != "" {
			scope += " on lines matching " + e.line
		}
		problems = append(problems, fmt.Sprintf("the allowlist entry for %s excuses nothing any more (%s): delete it from allowedWords", scope, e.why))
	}
	return problems
}

func abbreviate(text string) string {
	const limit = 100
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return text
}
