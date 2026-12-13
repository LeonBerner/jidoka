package ship

import (
	"regexp"
	"strings"
)

// forgeClosingWords are the keywords GitHub and Forgejo close an issue with.
const forgeClosingWords = `close|closes|closed|fix|fixes|fixed|resolve|resolves|resolved`

// trackerClosingWords are the magic words Linear closes an issue with.
const trackerClosingWords = forgeClosingWords + `|closing|fixing|resolving|complete|completes|completed|completing|implement|implements|implemented|implementing`

// AddIssueLink ends body with the line that links the pull request to the job's
// issue, $JIDOKA_ISSUE: "#12" or "owner/repo#12" on the forge, or a tracker's
// identifier such as "ENG-123". When closes, the line closes the issue on merge:
// "Closes #12", or "Fixes ENG-123" for a tracker. Otherwise it only links it,
// "Part of #12", as when the pull request does not target the default branch,
// where GitHub ignores a closing keyword. A body that already closes the issue,
// in any case and with or without a colon, or already names it as "Part of",
// stays as it is, so a template's own line is not doubled. An empty issue
// leaves the body alone.
func AddIssueLink(body, issue string, closes bool) string {
	issue = strings.TrimSpace(issue)
	if issue == "" {
		return body
	}
	forgeIssue := strings.Contains(issue, "#")
	words := trackerClosingWords
	if forgeIssue {
		words = forgeClosingWords
	}
	if mentions(body, `(?:`+words+`|part\s+of)`, issue) {
		return body
	}
	line := "Part of " + issue
	switch {
	case closes && forgeIssue:
		line = "Closes " + issue
	case closes:
		line = "Fixes " + issue
	}
	return appendSection(body, line+"\n")
}

// mentions reports whether body has one of words, then an optional colon, then
// issue, as a whole word. "#12" is not "#123", and "ENG-1" is not "ENG-12".
func mentions(body, words, issue string) bool {
	pattern := `(?i)(?:^|[^\w])` + words + `:?\s+` + regexp.QuoteMeta(issue) + `(?:$|[^\w])`
	return regexp.MustCompile(pattern).MatchString(body)
}
