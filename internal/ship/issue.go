package ship

import (
	"regexp"
	"strings"
)

// LinkIssue ends a pull request's body with the line that links it to the
// issue its job works on, issue as $JIDOKA_ISSUE names it: #12, owner/repo#12,
// or a Linear identifier such as ENG-123. repo is the job's repository as
// owner/name, so a body that names the issue as owner/name#12 counts as naming
// #12.
//
// When closes is true the line closes the issue on merge, "Closes #12" on a
// forge and "Fixes ENG-123" for Linear, and a body that already closes the
// issue is left as it is, so a pull request template's own line is not
// doubled. When closes is false, because the pull request does not merge into
// the default branch and the forge would ignore a closing keyword, the line is
// "Part of #12", which links without closing. An empty issue leaves the body as
// it is.
func LinkIssue(body, issue, repo string, closes bool) string {
	issue = strings.TrimSpace(issue)
	if issue == "" {
		return body
	}
	linear := !strings.Contains(issue, "#")
	if closes {
		words := gitHubClosingWords
		if linear {
			words = linearClosingWords
		}
		if mentions(body, words, issue, repo) {
			return body
		}
		if linear {
			return appendSection(body, "Fixes "+issue+"\n")
		}
		return appendSection(body, "Closes "+issue+"\n")
	}
	if mentions(body, `part\s+of`, issue, repo) {
		return body
	}
	return appendSection(body, "Part of "+issue+"\n")
}

// The words that close an issue: GitHub's, which Forgejo shares by default,
// and Linear's. Both match in any case and may end in a colon.
const (
	gitHubClosingWords = `close[sd]?|fix(?:e[sd])?|resolve[sd]?`
	linearClosingWords = `close[sd]?|fix(?:e[sd])?|resolve[sd]?|complete[sd]?|implement(?:s|ed)?`
)

// mentions reports whether body has one of words, then an optional colon,
// then issue. An issue in the job's repository, #12, also matches when it is
// named as repo#12.
func mentions(body, words, issue, repo string) bool {
	reference := regexp.QuoteMeta(issue)
	if number, ok := strings.CutPrefix(issue, "#"); ok && repo != "" {
		reference = `(?:` + regexp.QuoteMeta(repo) + `)?#` + regexp.QuoteMeta(number)
	}
	pattern := `(?i)(?:^|[^\w])(?:` + words + `):?\s+` + reference + `(?:$|[^\w-])`
	return regexp.MustCompile(pattern).MatchString(body)
}
