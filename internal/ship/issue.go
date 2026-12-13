package ship

import (
	"regexp"
	"strings"
)

// closingKeywords are the words GitHub and Forgejo close an issue by when a
// pull request into the default branch names it after one, in any case and
// with an optional colon. Linear's closing words include them.
const closingKeywords = `close|closes|closed|fix|fixes|fixed|resolve|resolves|resolved`

// AddIssue ends a pull request's body with the line that links it to the
// issue its job works on, the reference in $JIDOKA_ISSUE: Closes #12 for an
// issue on the forge, or Fixes ENG-123 for an issue on a tracker such as
// Linear, so the forge or the tracker shows the pull request on the issue and
// closes the issue when it merges. A body that already closes the issue stays
// as it is. GitHub ignores a closing keyword in a pull request whose base is
// not the default branch, so there an issue on the forge gets Part of #12,
// which only links it, and Jidoka's tracker closes it on merge. No issue
// leaves the body as it is.
func AddIssue(body, issue string, defaultBase bool) string {
	if issue == "" {
		return body
	}
	reference := regexp.QuoteMeta(issue) + `\b`
	if regexp.MustCompile(`(?i)(^|\W)(` + closingKeywords + `):?\s+` + reference).MatchString(body) {
		return body
	}
	line := "Fixes " + issue
	if onForge := strings.Contains(issue, "#"); onForge {
		line = "Closes " + issue
		if !defaultBase {
			if regexp.MustCompile(`(?i)(^|\W)part of:?\s+` + reference).MatchString(body) {
				return body
			}
			line = "Part of " + issue
		}
	}
	return appendSection(body, line+"\n")
}
