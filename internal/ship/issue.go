package ship

import (
	"regexp"
	"strings"
)

// closingKeywords are the words GitHub and Forgejo close an issue with when a
// pull request into the default branch merges, in any case and with an
// optional colon. Linear takes the same words.
const closingKeywords = `close|closes|closed|fix|fixes|fixed|resolve|resolves|resolved`

// AddIssueLink ends a pull request's body with the line that names the job's
// issue, so the forge or tracker lists the pull request on it: `Closes #12`
// for an issue on the forge, `Fixes ENG-123` for an issue in a tracker such as
// Linear. When closes is false, because the pull request targets a branch
// other than the default one and the forge ignores closing words there, the
// line is `Part of #12`, which links without closing. A body that already
// has such a line for the issue, such as one a template wrote, is left alone,
// and so is every body when issue is empty.
func AddIssueLink(body, issue string, closes bool) string {
	issue = strings.TrimSpace(issue)
	if issue == "" {
		return body
	}
	keyword := "Closes"
	if !strings.Contains(issue, "#") {
		keyword = "Fixes"
	}
	if !closes {
		keyword = "Part of"
	}
	if namesIssue(body, issue, closes) {
		return body
	}
	return appendSection(body, keyword+" "+issue+"\n")
}

// namesIssue reports whether body already has a line that links issue: with
// a closing keyword, or with `Part of` when the link does not close. The
// reference ends at a character that cannot continue it, so #12 is not #123.
func namesIssue(body, issue string, closes bool) bool {
	words := `part of`
	if closes {
		words = closingKeywords
	}
	pattern := `(?i)(?:^|[^\w])(?:` + words + `):?[ \t]+` + regexp.QuoteMeta(issue) + `(?:$|[^\w-])`
	return regexp.MustCompile(pattern).MatchString(body)
}
