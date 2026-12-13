package ship

import (
	"regexp"
	"strings"
)

// The words that close an issue when a pull request's body puts them before it. GitHub and
// Forgejo read the first set, case-insensitive, with an optional colon after the word, and
// Linear the second.
const (
	forgeClosingWords  = `close|closes|closed|fix|fixes|fixed|resolve|resolves|resolved`
	linearClosingWords = `close|closes|closed|closing|fix|fixes|fixed|fixing|resolve|resolves|resolved|resolving|` +
		`complete|completes|completed|completing|implement|implements|implemented|implementing`
)

// LinkIssue ends a pull request's body with the line that links it to the issue its job works
// on, which $JIDOKA_ISSUE names: "Closes #12" for an issue on the forge, so the issue lists the
// pull request and the forge closes it on merge, and "Fixes ENG-123" for a Linear issue, which
// Linear's GitHub integration links. repo is the pull request's repository as owner/repo, and
// toDefault whether it merges into the default branch. GitHub ignores a closing word in a pull
// request into another branch, so that one gets "Part of #12", which still links the issue and
// leaves closing it to Jidoka.
//
// A body that already has the line, or closes the issue in its own words, such as a pull
// request template's "Fixes: #12", is left as it is. An empty issue leaves every body as it is.
func LinkIssue(body, issue, repo string, toDefault bool) string {
	issue = strings.TrimSpace(issue)
	if issue == "" {
		return body
	}
	words, line := forgeClosingWords, "Closes "+issue
	switch {
	case !strings.Contains(issue, "#"):
		words, line = linearClosingWords, "Fixes "+issue
	case !toDefault:
		words, line = words+`|part of`, "Part of "+issue
	}
	if names(body, words, issueForms(issue, repo)) {
		return body
	}
	return appendSection(body, line+"\n")
}

// issueForms are the ways a body can name the issue: an issue in the pull request's own
// repository is "#12" and "owner/repo#12".
func issueForms(issue, repo string) []string {
	forms := []string{regexp.QuoteMeta(issue)}
	if strings.HasPrefix(issue, "#") && repo != "" {
		forms = append(forms, regexp.QuoteMeta(repo+issue))
	}
	return forms
}

// names reports whether body puts one of words before one of the issue's forms, as a whole
// word that a colon may follow, so "Fixes: #12" names #12 and "Fixes #123" and "prefixes #12"
// do not.
func names(body, words string, forms []string) bool {
	pattern := `(?i)(?:^|[^\w])(?:` + words + `):?[ \t]+(?:` + strings.Join(forms, "|") + `)(?:[^\w]|$)`
	return regexp.MustCompile(pattern).MatchString(body)
}
