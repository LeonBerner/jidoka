package archtest

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// maxWords is the longest sentence the prose rule lets through. The writing
// guide asks for 20 words in a procedure and 25 in a description, and lets a
// sentence run a few words over. The rule fails one that runs far over.
const maxWords = 30

// filler are the words and phrases the writing guide forbids: hype, and the
// words a language model reaches for when it has nothing exact to say.
var filler = regexp.MustCompile(`(?i)\b(delve[sd]?|leverag(e|es|ed|ing)|robust(ly|ness)?|seamless(ly)?|utili[sz](e|es|ed|ing|ation)|meticulous(ly)?|intricate|tapestry|testament|pivotal|crucial(ly)?|additionally|furthermore|moreover|effortless(ly)?|in order to|it is worth noting|note that)\b`)

var (
	fence       = regexp.MustCompile("^\\s*(```|~~~)")
	codeSpan    = regexp.MustCompile("`+[^`]*`+")
	linkTarget  = regexp.MustCompile(`\]\([^)]*\)`)
	autolink    = regexp.MustCompile(`<https?://[^>]*>|https?://\S+`)
	htmlTag     = regexp.MustCompile(`<[^>]*>`)
	entity      = regexp.MustCompile(`&#?\w+;`)
	listItem    = regexp.MustCompile(`^\s*([-*+]|\d+[.)])\s+`)
	sentenceEnd = regexp.MustCompile(`[.!?]["')\]*]*\s+`)
)

// A sentence is the prose of one sentence, and the line it starts on.
type sentence struct {
	line int
	text string
}

// checkProse returns where the Markdown people write breaks the rules of
// docs/writing.md that a program can check: no semicolon, no dash and no
// filler in prose, and no sentence over maxWords. It reads prose only: code
// blocks, code spans, link targets and HTML are not prose. A table cell or a
// heading may be a fragment, so only the sentence rule skips them.
func checkProse(files map[string][]byte) []string {
	var problems []string
	for _, file := range sortedKeys(files) {
		if !writtenProse(file) {
			continue
		}
		for _, s := range proseLines(string(files[file])) {
			where := fmt.Sprintf("%s:%d", file, s.line)
			if strings.Contains(s.text, ";") {
				problems = append(problems, fmt.Sprintf("%s has a semicolon (%s): write two sentences, or a list", where, abbreviate(s.text)))
			}
			if strings.ContainsAny(s.text, "—–") || strings.Contains(s.text, " -- ") {
				problems = append(problems, fmt.Sprintf("%s has a dash (%s): use a full stop, a comma, a colon or parentheses", where, abbreviate(s.text)))
			}
			if word := filler.FindString(s.text); word != "" {
				problems = append(problems, fmt.Sprintf("%s says %q (%s): say the exact thing, or nothing", where, word, abbreviate(s.text)))
			}
		}
		for _, s := range sentences(string(files[file])) {
			if n := len(strings.Fields(s.text)); n > maxWords {
				problems = append(problems, fmt.Sprintf("%s:%d has a sentence of %d words, over %d (%s): split it", file, s.line, n, maxWords, abbreviate(s.text)))
			}
		}
	}
	return problems
}

// writtenProse reports whether people write file as prose: Markdown that no
// tool writes and no test reads as a fixture.
func writtenProse(file string) bool {
	if path.Ext(file) != ".md" || skipped(file) || file == "CHANGELOG.md" {
		return false
	}
	for _, segment := range strings.Split(file, "/") {
		if segment == "testdata" {
			return false
		}
	}
	return true
}

// proseLines returns each line of a Markdown document outside code blocks and
// front matter, with code spans, link targets, URLs and HTML taken out.
func proseLines(doc string) []sentence {
	var lines []sentence
	inFence, inFrontMatter := false, false
	for i, raw := range strings.Split(doc, "\n") {
		switch {
		case i == 0 && raw == "---":
			inFrontMatter = true
			continue
		case inFrontMatter:
			inFrontMatter = raw != "---"
			continue
		case fence.MatchString(raw):
			inFence = !inFence
			continue
		case inFence:
			continue
		}
		text := codeSpan.ReplaceAllString(raw, "code")
		text = linkTarget.ReplaceAllString(text, "]")
		text = autolink.ReplaceAllString(text, "link")
		text = htmlTag.ReplaceAllString(text, "")
		text = entity.ReplaceAllString(text, "")
		if strings.TrimSpace(text) != "" {
			lines = append(lines, sentence{line: i + 1, text: text})
		}
	}
	return lines
}

// sentences splits the prose of a Markdown document into sentences. A blank
// line, a heading, a table row and a list item each end the sentence before
// them. Headings and table rows are left out.
func sentences(doc string) []sentence {
	var out []sentence
	var paragraph []sentence
	flush := func() {
		var text strings.Builder
		starts := make([]int, len(paragraph)) // where each line starts in text
		for i, l := range paragraph {
			if i > 0 {
				text.WriteByte(' ')
			}
			starts[i] = text.Len()
			text.WriteString(l.text)
		}
		lineAt := func(offset int) int {
			n := 0
			for i, start := range starts {
				if start <= offset {
					n = paragraph[i].line
				}
			}
			return n
		}
		joined := text.String()
		offset := 0
		for _, end := range sentenceEnd.FindAllStringIndex(joined+" ", -1) {
			to := min(end[1], len(joined))
			if s := strings.TrimSpace(joined[offset:to]); s != "" {
				out = append(out, sentence{line: lineAt(offset), text: s})
			}
			offset = end[1]
		}
		if offset < len(joined) {
			if s := strings.TrimSpace(joined[offset:]); s != "" {
				out = append(out, sentence{line: lineAt(offset), text: s})
			}
		}
		paragraph = nil
	}
	for _, l := range proseLines(doc) {
		trimmed := strings.TrimSpace(l.text)
		skip := strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "|")
		last := len(paragraph) - 1
		if skip || listItem.MatchString(l.text) || last >= 0 && l.line != paragraph[last].line+1 {
			flush()
		}
		if skip {
			continue
		}
		paragraph = append(paragraph, sentence{line: l.line, text: strings.TrimSpace(listItem.ReplaceAllString(trimmed, ""))})
	}
	flush()
	return out
}
