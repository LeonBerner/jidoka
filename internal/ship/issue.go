package ship

import (
	"regexp"
	"strings"
)

// issueLink is how a pull request's body links an issue, so the forge or the
// tracker shows the pull request on the issue: the word it writes, and the
// words that already do it, in the forms the forge or tracker reads.
type issueLink struct {
	word  string
	words string
}

var (
	// closesForgeIssue closes a GitHub or Forgejo issue when the pull request
	// merges into the default branch.
	closesForgeIssue = issueLink{word: "Closes", words: `close[sd]?|fix(?:e[sd])?|resolve[sd]?`}
	// partOfForgeIssue only mentions the issue. GitHub ignores a closing word
	// in a pull request into any branch but the default, so the issue is
	// linked without one. A tracker's job has its issue closed by Jidoka on
	// merge; any other job leaves it open.
	partOfForgeIssue = issueLink{word: "Part of", words: `close[sd]?|fix(?:e[sd])?|resolve[sd]?|part\s+of`}
	// fixesTrackerIssue is Linear's: its magic words with an issue's
	// identifier link the pull request, and move the issue on merge.
	fixesTrackerIssue = issueLink{word: "Fixes", words: `clos(?:e[sd]?|ing)|fix(?:e[sd]|ing)?|resolv(?:e[sd]?|ing)|complet(?:e[sd]?|ing)|implement(?:s|ed|ing)?`}
)

// AddIssueLink ends body with the line that links the pull request to issue,
// $JIDOKA_ISSUE: "Closes #12" for an issue on the forge, "Fixes ENG-123" for
// a tracker's identifier. A pull request into base, a branch other than the
// default, gets "Part of #12", since the forge closes no issue on its merge.
// A body that already links the issue, in any case and with or without a
// colon after the word, is left as it is, and so is any body when issue is
// empty.
func AddIssueLink(body, issue, base string) string {
	issue = strings.TrimSpace(issue)
	if issue == "" {
		return body
	}
	link := fixesTrackerIssue
	if strings.Contains(issue, "#") {
		link = closesForgeIssue
		if base != "" {
			link = partOfForgeIssue
		}
	}
	linked := regexp.MustCompile(`(?i)(?:^|[^\w])(?:` + link.words + `):?\s+` + regexp.QuoteMeta(issue) + `(?:$|[^\w-])`)
	if linked.MatchString(body) {
		return body
	}
	return appendSection(body, link.word+" "+issue+"\n")
}
