package archtest

import (
	"fmt"
	"go/scanner"
	"go/token"
	"path"
	"regexp"
	"strings"
)

// directive matches a comment that is an instruction to a tool, not prose.
var directive = regexp.MustCompile(`^(go:|nolint|lint:|export |line |\+build|eslint|prettier|@ts-|istanbul|shellcheck|noqa|type:|pragma|#region|#endregion|biome-)`)

// checkComments returns where the comments in code break the rules of
// docs/writing.md that a program can check. It reads Go, proto, TypeScript,
// shell and Python files that people write. Code in a comment is not prose:
// an indented line of a Go doc comment is code, as go doc shows it.
func checkComments(files map[string][]byte) []string {
	var problems []string
	add := func(file string, line int, format string, args ...any) {
		problems = append(problems, fmt.Sprintf("%s:%d %s", file, line, fmt.Sprintf(format, args...)))
	}
	for _, file := range sortedKeys(files) {
		if doc, ok := commentText(file, files[file]); ok {
			checkText(file, doc, add)
		}
	}
	return problems
}

// commentText returns the comments of a code file as Markdown. Each comment
// stays on its line of the file, and every other line is blank. A comment that
// follows code on its line becomes a list item of its own. As a result, the
// comments on the fields of a struct do not join into one sentence. It reports
// false for a file that is not code that people write.
func commentText(file string, src []byte) (string, bool) {
	if skipped(file) || isBinary(src) || strings.Contains("/"+file, "/testdata/") {
		return "", false
	}
	lines := make([]string, strings.Count(string(src), "\n")+1)
	switch path.Ext(file) {
	case ".go":
		if generated.Match(src) {
			return "", false
		}
		goComments(src, lines)
	case ".proto", ".ts", ".tsx":
		slashComments(string(src), lines)
	case ".sh", ".py":
		hashComments(string(src), lines)
	default:
		return "", false
	}
	return strings.Join(lines, "\n"), true
}

// goComments puts the comments of a Go file into lines.
func goComments(src []byte, lines []string) {
	fset := token.NewFileSet()
	f := fset.AddFile("", fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(f, src, nil, scanner.ScanComments)
	lastCode := 0 // the line of the last token that is not a comment
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			return
		}
		line := f.Line(pos)
		if tok != token.COMMENT {
			lastCode = f.Line(pos + token.Pos(max(len(lit), 1)) - 1)
			continue
		}
		trailing := line == lastCode
		for i, text := range strings.Split(lit, "\n") {
			text = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(text), "//"), "/*")
			text = strings.TrimSuffix(text, "*/")
			if i > 0 {
				text = strings.TrimPrefix(strings.TrimLeft(text, " \t"), "*")
			}
			put(lines, line+i, text, trailing)
		}
	}
}

// slashComments puts the // and /* */ comments of a proto or TypeScript file
// into lines. A // inside a string is not a comment: a line counts as code up
// to the first // that no open quote holds.
func slashComments(src string, lines []string) {
	inBlock := false
	for i, raw := range strings.Split(src, "\n") {
		text := strings.TrimSpace(raw)
		if inBlock {
			end := strings.Index(text, "*/")
			if end >= 0 {
				inBlock = false
				text = text[:end]
			}
			put(lines, i+1, strings.TrimPrefix(text, "*"), false)
			continue
		}
		at := commentStart(raw)
		if at < 0 {
			continue
		}
		trailing := strings.TrimSpace(raw[:at]) != "" && strings.TrimSpace(raw[:at]) != "{"
		comment := raw[at:]
		if strings.HasPrefix(comment, "/*") {
			comment = strings.TrimPrefix(strings.TrimPrefix(comment, "/*"), "*")
			if end := strings.Index(comment, "*/"); end >= 0 {
				comment = comment[:end]
			} else {
				inBlock = true
			}
		} else {
			comment = strings.TrimPrefix(comment, "//")
		}
		put(lines, i+1, comment, trailing)
	}
}

// commentStart returns where a // or /* comment starts on a line of code, or
// -1. It skips what a quote holds, and a character after a backslash, as in
// the regular expression /^https?:\/\//.
func commentStart(line string) int {
	var quote byte
	for i := 0; i+1 < len(line); i++ {
		c := line[i]
		switch {
		case c == '\\':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '/' && (line[i+1] == '/' || line[i+1] == '*'):
			return i
		}
	}
	return -1
}

// hashComments puts the # comments of a shell or Python file into lines. Only
// a comment on a line of its own counts, because a # after code can be part
// of the code.
func hashComments(src string, lines []string) {
	for i, raw := range strings.Split(src, "\n") {
		text := strings.TrimSpace(raw)
		if !strings.HasPrefix(text, "#") || i == 0 && strings.HasPrefix(text, "#!") {
			continue
		}
		put(lines, i+1, strings.TrimPrefix(text, "#"), false)
	}
}

// put sets the line of a comment to its text as Markdown. It leaves out a tool
// directive and an indented line, which is code. It keeps an indented list
// item, and makes a trailing comment a list item.
func put(lines []string, line int, text string, trailing bool) {
	if line < 1 || line > len(lines) {
		return
	}
	trimmed := strings.TrimSpace(text)
	switch {
	case trimmed == "", directive.MatchString(trimmed):
		return
	case trailing:
		lines[line-1] = "- " + trimmed
	case strings.HasPrefix(text, "  ") || strings.HasPrefix(text, "\t") || strings.HasPrefix(text, " \t"):
		if listItem.MatchString(text) {
			lines[line-1] = trimmed
		}
	default:
		lines[line-1] = trimmed
	}
}
