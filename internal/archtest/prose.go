package archtest

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// The limits of docs/writing.md. A sentence has at most maxWords words. A
// paragraph or a list item has at most maxSentences sentences, and a numbered
// step at most maxStepSentences: its instruction, and what happens next.
const (
	maxWords         = 25
	maxSentences     = 6
	maxStepSentences = 3
)

// filler are the words and phrases the writing guide forbids: hype, and the
// words a language model reaches for when it has nothing exact to say.
var filler = regexp.MustCompile(`(?i)\b(delve[sd]?|leverag(e|es|ed|ing)|robust(ly|ness)?|seamless(ly)?|utili[sz](e|es|ed|ing|ation)|meticulous(ly)?|intricate|tapestry|testament|pivotal|crucial(ly)?|additionally|furthermore|moreover|effortless(ly)?|in order to|it is worth noting|note that|this (section|document)|the following)\b`)

// joiner matches a sentence that starts with "So" or "But" to join it to the
// one before.
var joiner = regexp.MustCompile(`^(\*\*[^*]*\*\*\s*)?(So|But)\b`)

// contraction matches a contraction. A possessive such as "the job's" is not
// one.
var contraction = regexp.MustCompile(`(?i)\b(\w+n['’]t|(it|that|there|what|who|here|let)['’]s|\w+['’](re|ll|ve|d))\b`)

var (
	fence       = regexp.MustCompile("^\\s*(```|~~~)")
	codeSpan    = regexp.MustCompile("`+[^`]*`+")
	linkTarget  = regexp.MustCompile(`\]\([^)]*\)`)
	autolink    = regexp.MustCompile(`<https?://[^>]*>|https?://\S+`)
	htmlTag     = regexp.MustCompile(`<[^>]*>`)
	entity      = regexp.MustCompile(`&#?\w+;`)
	quoted      = regexp.MustCompile(`"[^"]*"|“[^”]*”`)
	listItem    = regexp.MustCompile(`^\s*([-*+]|\d+[.)])\s+`)
	stepItem    = regexp.MustCompile(`^\s*\d+[.)]\s+`)
	sentenceEnd = regexp.MustCompile(`[.!?]["')\]*]*\s+`)
)

// A sentence is the prose of one sentence, and the line it starts on.
type sentence struct {
	line int
	text string
}

// A paragraph is a run of prose lines, or one list item. A step is an item of
// a numbered list.
type paragraph struct {
	line      int
	step      bool
	sentences []sentence
}

// checkProse returns where the Markdown people write breaks the rules of
// docs/writing.md that a program can check. It reads prose only: code blocks,
// code spans, link targets and HTML are not prose. A table cell or a heading
// may be a fragment, so the rules on length skip them. Text in quotes is what a
// program prints or a person types, so the contraction rule skips it.
func checkProse(files map[string][]byte) []string {
	var problems []string
	add := func(file string, line int, format string, args ...any) {
		problems = append(problems, fmt.Sprintf("%s:%d %s", file, line, fmt.Sprintf(format, args...)))
	}
	for _, file := range sortedKeys(files) {
		if !writtenProse(file) {
			continue
		}
		doc := string(files[file])
		for _, s := range proseLines(doc) {
			if strings.Contains(s.text, ";") {
				add(file, s.line, "has a semicolon (%s): write two sentences, or a list", abbreviate(s.text))
			}
			if strings.ContainsAny(s.text, "—–") || strings.Contains(s.text, " -- ") {
				add(file, s.line, "has a dash (%s): use a full stop, a comma, a colon or parentheses", abbreviate(s.text))
			}
			if word := filler.FindString(s.text); word != "" {
				add(file, s.line, "says %q (%s): say the exact thing, or nothing", word, abbreviate(s.text))
			}
			if word := contraction.FindString(quoted.ReplaceAllString(s.text, "")); word != "" {
				add(file, s.line, "has the contraction %q (%s): write the words out", word, abbreviate(s.text))
			}
		}
		for _, p := range paragraphs(doc) {
			for _, s := range p.sentences {
				if n := len(strings.Fields(s.text)); n > maxWords {
					add(file, s.line, "has a sentence of %d words, over %d (%s): split it", n, maxWords, abbreviate(s.text))
				}
				if m := joiner.FindStringSubmatch(s.text); m != nil {
					add(file, s.line, "starts a sentence with %q (%s): join it to the sentence before, or say why in words", m[2], abbreviate(s.text))
				}
			}
			switch n := len(p.sentences); {
			case p.step && n > maxStepSentences:
				add(file, p.line, "has a step of %d sentences, over %d: give a step one instruction, and move the rest out of the list", n, maxStepSentences)
			case n > maxSentences:
				add(file, p.line, "has a paragraph of %d sentences, over %d: split it by topic", n, maxSentences)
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

// paragraphs splits the prose of a Markdown document into paragraphs of
// sentences. A blank line, a heading, a table row and a list item each end the
// paragraph before them. Headings and table rows are left out.
func paragraphs(doc string) []paragraph {
	var out []paragraph
	var lines []sentence
	step := false
	flush := func() {
		if len(lines) > 0 {
			out = append(out, paragraph{line: lines[0].line, step: step, sentences: split(lines)})
		}
		lines, step = nil, false
	}
	for _, l := range proseLines(doc) {
		trimmed := strings.TrimSpace(l.text)
		skip := strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "|")
		item := listItem.MatchString(l.text)
		last := len(lines) - 1
		if skip || item || last >= 0 && l.line != lines[last].line+1 {
			flush()
		}
		if skip {
			continue
		}
		if item {
			step = stepItem.MatchString(l.text)
		}
		lines = append(lines, sentence{line: l.line, text: strings.TrimSpace(listItem.ReplaceAllString(trimmed, ""))})
	}
	flush()
	return out
}

// sentences returns every sentence of a Markdown document's prose.
func sentences(doc string) []sentence {
	var out []sentence
	for _, p := range paragraphs(doc) {
		out = append(out, p.sentences...)
	}
	return out
}

// split joins the lines of one paragraph and splits them into sentences, each
// with the line it starts on.
func split(lines []sentence) []sentence {
	var text strings.Builder
	starts := make([]int, len(lines)) // where each line starts in text
	for i, l := range lines {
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
				n = lines[i].line
			}
		}
		return n
	}
	joined := text.String()
	var out []sentence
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
	return out
}
