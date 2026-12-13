package ship

import (
	"regexp"
	"strings"
)

// The words that close an issue when a pull request's body names it after
// one. GitHub and Forgejo read the first set. Linear reads more, and an
// issue identifier such as ENG-123 is Linear's.
const (
	forgeClosingWords  = `close|closes|closed|fix|fixes|fixed|resolve|resolves|resolved`
	linearClosingWords = forgeClosingWords + `|closing|fixing|resolving|complete|completes|completed|completing|implement|implements|implemented|implementing`
)

// AddIssueLink ends a pull request's body with the line that links it to the
// job's issue, so the issue lists the pull request and the merge closes the
// issue: "Closes #12" on a forge, "Fixes ENG-123" for Linear. A body that
// already closes the issue is left alone, so a template's own line is not
// doubled. When the pull request targets a branch other than the default
// one, a forge ignores closing words, so the line is "Part of #12": the issue
// still lists the pull request, and Jidoka closes it after the merge. An empty
// issue leaves the body as it is.
func AddIssueLink(body, issue string, defaultBase bool) string {
	issue = strings.TrimSpace(issue)
	if issue == "" {
		return body
	}
	ref := regexp.QuoteMeta(issue)
	words, line := forgeClosingWords, "Closes "+issue
	if tracked := !strings.Contains(issue, "#"); tracked {
		// Linear links and moves its issue on any merge, and Jidoka moves it
		// to Done too, so its line closes whatever the base.
		words, line = linearClosingWords, "Fixes "+issue
	} else if !defaultBase {
		words, line = forgeClosingWords+`|part\s+of`, "Part of "+issue
	}
	names := regexp.MustCompile(`(?i)(?:^|[^\w])(?:` + words + `)(?:\s*:\s*|\s+)` + ref + `(?:$|[^\w])`)
	if names.MatchString(body) {
		return body
	}
	return appendSection(body, line+"\n")
}
