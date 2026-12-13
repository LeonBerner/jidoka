package ship

import (
	"regexp"
	"strings"
)

// The words that close an issue when its pull request merges: GitHub's and
// Forgejo's for an issue on the forge, and Linear's for a tracker identifier.
// Each matches in any case.
const (
	forgeClosingWords   = `close|closes|closed|fix|fixes|fixed|resolve|resolves|resolved`
	trackerClosingWords = forgeClosingWords + `|closing|fixing|resolving|complete|completes|completed|completing|implement|implements|implemented|implementing`
	// linkingWords link an issue without closing it.
	linkingWords = `part\s+of|refs?|references|related\s+to|contributes\s+to|towards`
)

// AddIssueLink ends a pull request's body with the line that links it to the
// job's issue, so the forge and the tracker list the pull request on the issue.
// issue is $JIDOKA_ISSUE: #12 or owner/repo#12 on the forge, or a tracker's
// identifier such as ENG-123. repo is the pull request's repository as
// owner/repo, so owner/repo#12 there names the same issue as #12.
//
// When the pull request merges into the default branch, closes is true and
// the line is Closes #12, or Fixes ENG-123 for a tracker, so the merge closes
// the issue. Into any other branch GitHub ignores the closing words, so the
// line is Part of #12, which only links it. A body that already has such a
// line for the issue, as a pull request template may, stays as it is. With no
// issue the body stays as it is.
func AddIssueLink(body, issue, repo string, closes bool) string {
	if issue == "" {
		return body
	}
	forgeIssue := strings.Contains(issue, "#")
	closing := trackerClosingWords
	if forgeIssue {
		closing = forgeClosingWords
	}
	words := closing
	if !closes {
		words += "|" + linkingWords
	}
	names := []string{regexp.QuoteMeta(issue)}
	if number, ok := strings.CutPrefix(issue, "#"); ok && repo != "" {
		names = append(names, regexp.QuoteMeta(repo+"#"+number))
	}
	linked := regexp.MustCompile(`(?i)(?:^|\W)(?:` + words + `)\s*:?\s+(?:` + strings.Join(names, "|") + `)(?:$|\W)`)
	if linked.MatchString(body) {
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
