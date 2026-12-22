package ship

import (
	"regexp"
	"strings"
)

// closingKeywords are the words that GitHub and Forgejo close an issue by. A
// pull request into the default branch closes an issue that it names after one
// of them. The word can be in any case and have an optional colon. Linear's
// closing words include them.
const closingKeywords = `close|closes|closed|fix|fixes|fixed|resolve|resolves|resolved`

// AddIssue writes Closes #12 for an issue on the forge, or Fixes ENG-123 for an
// issue on a tracker such as Linear. A body that already closes the issue stays
// as it is.
//
// GitHub ignores a closing keyword in a pull request whose base is not the
// default branch. So there an issue on the forge gets Part of #12, which only
// links it, and Jidoka's tracker closes it on merge.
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

// An agent may write a closing keyword before the issue in the body. That
// keyword becomes Part of too, or the first part to merge would close the
// issue.
func AddPartOf(body, issue string) string {
	if issue == "" {
		return body
	}
	reference := regexp.QuoteMeta(issue) + `\b`
	closing := regexp.MustCompile(`(?i)(^|\W)(?:` + closingKeywords + `):?(\s+)(` + reference + `)`)
	body = closing.ReplaceAllString(body, "${1}Part of${2}${3}")
	if regexp.MustCompile(`(?i)(^|\W)part of:?\s+` + reference).MatchString(body) {
		return body
	}
	return appendSection(body, "Part of "+issue+"\n")
}

// AddParentJob leaves the body as it is when the job has no parent or Jidoka
// has no public URL.
func AddParentJob(body, parentID, link string) string {
	if !linkable(parentID, link) {
		return body
	}
	return appendSection(body, "Linked job of ["+parentID+"]("+link+"), which lists every pull request of this work.\n")
}

// linkable says whether Markdown reads the two as one link.
func linkable(text, link string) bool {
	return text != "" && link != "" && !strings.ContainsAny(link, " \t\r\n()<>[]") && !strings.ContainsAny(text, " \t\r\n[]")
}
