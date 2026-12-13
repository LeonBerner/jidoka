package ship

import (
	"regexp"
	"strings"
)

// IssueEnv names the issue a job's pull request works on, as the run request's Issue gives
// it: #12, owner/repo#12, or a tracker's identifier such as ENG-123.
const IssueEnv = "JIDOKA_ISSUE"

// closingWords are the keywords GitHub and Forgejo close an issue by, and Linear too.
const closingWords = `close[sd]?|fix(?:e[sd])?|resolve[sd]?`

// AddIssueLink ends body with the line that links its pull request to issue, so the forge
// and the tracker show one on the other: "Closes #12", or "Fixes ENG-123" for a tracker's
// identifier. A pull request into a branch other than the default one gets "Part of #12",
// because GitHub ignores a closing keyword there, so the issue links and stays open. A body
// that already links the issue that way, in any case and with or without a colon, is left
// as it is, and so is every body when issue is empty.
func AddIssueLink(body, issue string, defaultBase bool) string {
	issue = strings.TrimSpace(issue)
	if issue == "" {
		return body
	}
	words, line := closingWords, "Closes "+issue
	if !strings.Contains(issue, "#") {
		line = "Fixes " + issue
	}
	if !defaultBase {
		words, line = closingWords+`|part\s+of`, "Part of "+issue
	}
	links := regexp.MustCompile(`(?i)(?:^|[^\w/])(?:` + words + `):?\s+` + regexp.QuoteMeta(issue) + `(?:$|[^\w/-])`)
	if links.MatchString(body) {
		return body
	}
	return appendSection(body, line+"\n")
}
