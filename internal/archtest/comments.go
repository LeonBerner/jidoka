package archtest

import (
	"fmt"
	"go/scanner"
	"go/token"
	"path"
	"regexp"
	"strings"
)

var directive = regexp.MustCompile(`^(go:|nolint|lint:|export |line |\+build|eslint|prettier|@ts-|istanbul|shellcheck|noqa|type:|pragma|#region|#endregion|biome-)`)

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

func goComments(src []byte, lines []string) {
	fset := token.NewFileSet()
	f := fset.AddFile("", fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(f, src, nil, scanner.ScanComments)
	lastCode := 0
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

// Only a # comment on a line of its own counts, because a # after code can be part of the code.
func hashComments(src string, lines []string) {
	for i, raw := range strings.Split(src, "\n") {
		text := strings.TrimSpace(raw)
		if !strings.HasPrefix(text, "#") || i == 0 && strings.HasPrefix(text, "#!") {
			continue
		}
		put(lines, i+1, strings.TrimPrefix(text, "#"), false)
	}
}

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
