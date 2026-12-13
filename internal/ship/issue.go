package ship

import (
	"regexp"
	"strings"
)

// linkWords are the words before an issue's reference that already link a
// pull request to it: GitHub's and Forgejo's closing keywords, Linear's
// closing magic words, and the non-closing "part of" a body may say instead.
const linkWords = `close[sd]?|closing|fix(?:e[sd])?|fixing|resolve[sd]?|resolving|complete[sd]?|completing|implement(?:s|ed|ing)?|part\s+of`

// AddIssueLink ends body with the line that links the pull request to its
// issue, and closes the issue when the pull request merges: "Closes #12" for
// an issue on the forge, written as #12 or owner/repo#12, and "Fixes ENG-123"
// for a Linear identifier. repo is the pull request's own repository, as
// owner/name, so a body that already says "Closes owner/repo#12" for #12 is
// left as it is. GitHub ignores a closing keyword on a pull request that does
// not target the default branch, so then the line is "Part of #12", which
// still links it, and Jidoka closes a tracker's issue on merge itself. A body
// that already links the issue, such as with a pull request template's own
// "Fixes: #12", and a job with no issue, keep their body.
func AddIssueLink(body, issue, repo string, defaultBase bool) string {
	issue = strings.TrimSpace(issue)
	if issue == "" || linksIssue(body, issue, repo) {
		return body
	}
	line := "Closes " + issue
	switch {
	case !strings.Contains(issue, "#"):
		line = "Fixes " + issue
	case !defaultBase:
		line = "Part of " + issue
	}
	return appendSection(body, line+"\n")
}

// linksIssue reports whether body already links issue with one of linkWords,
// in any case and with an optional colon after the word.
func linksIssue(body, issue, repo string) bool {
	references := []string{regexp.QuoteMeta(issue)}
	if strings.HasPrefix(issue, "#") && repo != "" {
		references = append(references, regexp.QuoteMeta(repo+issue))
	}
	pattern := regexp.MustCompile(`(?i)(?:^|[^\w])(?:` + linkWords + `)(?:\s*:\s*|\s+)(?:` + strings.Join(references, "|") + `)(?:$|[^\w-])`)
	return pattern.MatchString(body)
}
