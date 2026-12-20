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

// AddPartOf ends a pull request's body with Part of and the issue in
// $JIDOKA_PART_OF, the issue its job's work is one part of, so the forge or
// the tracker shows the pull request on the issue and does not close it when
// the pull request merges: the work closes it, or a person does, once every
// part is done. A closing keyword before the issue in the body, which an agent
// may have written, becomes Part of too, or the first part to merge would
// close it. No issue leaves the body as it is.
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

// AddParentJob ends a linked job's pull request's body with a link to the job
// that started it, whose page lists every job and pull request of the work, so
// a reviewer of one finds the others. No link, when the job has no parent or
// Jidoka no public URL, leaves the body as it is.
func AddParentJob(body, parentID, link string) string {
	if parentID == "" || link == "" || strings.ContainsAny(link, " \t\r\n()<>[]") || strings.ContainsAny(parentID, " \t\r\n[]") {
		return body
	}
	return appendSection(body, "Linked job of ["+parentID+"]("+link+"), which lists every pull request of this work.\n")
}
