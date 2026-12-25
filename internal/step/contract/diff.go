package contract

import (
	"iter"
	"strconv"
	"strings"
)

type LineKind int

const (
	// HeaderLine is outside every hunk: a file's header, a hunk's header, or
	// anything else.
	HeaderLine LineKind = iota
	AddedLine
	RemovedLine
	UnchangedLine
	// NoNewlineLine is "\ No newline at end of file", which is about the line
	// before it.
	NoNewlineLine
)

// DiffLines yields each line with its line ending. It counts each hunk's lines
// as its @@ header gives them, as patch tools do. So DiffLines never takes a
// removed line that reads like a header for one.
func DiffLines(diff string) iter.Seq2[LineKind, string] {
	return func(yield func(LineKind, string) bool) {
		oldLeft, newLeft := 0, 0
		for raw := range strings.Lines(diff) {
			line := strings.TrimRight(raw, "\r\n")
			kind := HeaderLine
			switch {
			case strings.HasPrefix(line, "diff --git "):
				oldLeft, newLeft = 0, 0
			case strings.HasPrefix(line, `\`):
				kind = NoNewlineLine
			case oldLeft > 0 || newLeft > 0:
				switch {
				case strings.HasPrefix(line, "+"):
					kind = AddedLine
					newLeft--
				case strings.HasPrefix(line, "-"):
					kind = RemovedLine
					oldLeft--
				default:
					kind = UnchangedLine
					oldLeft--
					newLeft--
				}
			case strings.HasPrefix(line, "@@ "):
				oldLeft, newLeft = hunkLengths(line)
			}
			if !yield(kind, raw) {
				return
			}
		}
	}
}

func HunkStarts(header string) (old, added int) {
	start := func(field string) int {
		first, _, _ := strings.Cut(strings.TrimLeft(field, "+-"), ",")
		line, err := strconv.Atoi(first)
		if err != nil {
			return 0
		}
		return line
	}
	if fields := strings.Fields(header); len(fields) > 2 {
		return start(fields[1]), start(fields[2])
	}
	return 0, 0
}

// A count missing from a "@@ -a,b +c,d @@" header is one line.
func hunkLengths(header string) (int, int) {
	fields := strings.Fields(header)
	if len(fields) < 3 {
		return 0, 0
	}
	return hunkLength(fields[1], "-"), hunkLength(fields[2], "+")
}

func hunkLength(field, sign string) int {
	lines, ok := strings.CutPrefix(field, sign)
	if !ok {
		return 0
	}
	_, count, hasCount := strings.Cut(lines, ",")
	if !hasCount {
		return 1
	}
	n, err := strconv.Atoi(count)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// GitHeaderPaths reads the two paths of a "diff --git a/X b/Y" line. An
// unquoted header is only unambiguous when both sides are the same path.
// Otherwise the rename or ---/+++ lines that follow name them.
func GitHeaderPaths(rest string) (string, string) {
	if strings.HasPrefix(rest, `"`) {
		oldPath, tail := quotedPrefix(rest)
		newPath := strings.TrimPrefix(tail, " ")
		if strings.HasPrefix(newPath, `"`) {
			newPath, _ = quotedPrefix(newPath)
		}
		return strings.TrimPrefix(oldPath, "a/"), strings.TrimPrefix(newPath, "b/")
	}
	if n := (len(rest) - len("a/ b/")) / 2; n > 0 && strings.HasPrefix(rest, "a/") && rest[2+n:] == " b/"+rest[2:2+n] {
		return rest[2 : 2+n], rest[2 : 2+n]
	}
	return "", ""
}

// DiffPath unquotes a path git quoted for its special characters.
func DiffPath(path string) string {
	if strings.HasPrefix(path, `"`) {
		unquoted, _ := quotedPrefix(path)
		return unquoted
	}
	return strings.TrimSuffix(path, "\t")
}

// quotedPrefix unquotes the C-style quoted string at the start of s and
// returns it with the rest of s.
func quotedPrefix(s string) (string, string) {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			if unquoted, err := strconv.Unquote(s[:i+1]); err == nil {
				return unquoted, s[i+1:]
			}
			return s[1:i], s[i+1:]
		}
	}
	return s, ""
}
