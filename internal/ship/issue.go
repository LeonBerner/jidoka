package ship

import (
	"regexp"
	"strings"
)

// IssueLink is the issue a pull request belongs to, as $JIDOKA_ISSUE names
// it: #12 or owner/repo#12 on a forge, or a tracker's identifier such as
// ENG-123 for Linear.
type IssueLink struct {
	// Ref is the reference. LinkIssue does nothing when it is empty.
	Ref string
	// Repo is the job's repository as owner/name, so a body that closes
	// owner/name#12 counts as closing #12.
	Repo string
	// Closes is false when the pull request does not merge into the default
	// branch, where GitHub ignores closing keywords: the line only links.
	Closes bool
}

// closingWords are the keywords GitHub and Forgejo close an issue with, and
// the ones Linear moves an issue with on merge.
const closingWords = `close[sd]?|closing|fix(?:e[sd]|ing)?|resolve[sd]?|resolving|complete[sd]?|completing|implement(?:s|ed|ing)?`

// linkingWords link an issue without closing it.
const linkingWords = `part\s+of|refs?|references?|related\s+to|contributes\s+to|towards?`

// LinkIssue appends the line that links the pull request's body to its issue:
// "Closes #12" on a forge, "Fixes ENG-123" for Linear, or "Part of #12" when
// the pull request does not close. A body that already closes the issue, in
// any case and with or without a colon, is left as it is, and so is one that
// already links it when the line would only link.
func LinkIssue(body string, issue IssueLink) string {
	ref := strings.TrimSpace(issue.Ref)
	if ref == "" {
		return body
	}
	forgeRef := strings.Contains(ref, "#")
	closes := issue.Closes || !forgeRef
	refs := []string{ref}
	if number, ok := strings.CutPrefix(ref, "#"); ok && issue.Repo != "" {
		refs = append(refs, issue.Repo+"#"+number)
	}
	if mentions(body, closingWords, refs) || (!closes && mentions(body, linkingWords, refs)) {
		return body
	}
	line := "Closes " + ref
	switch {
	case !forgeRef:
		line = "Fixes " + ref
	case !closes:
		line = "Part of " + ref
	}
	return appendSection(body, line+"\n")
}

// mentions reports whether body has one of words followed by one of refs.
func mentions(body, words string, refs []string) bool {
	quoted := make([]string, len(refs))
	for i, ref := range refs {
		quoted[i] = regexp.QuoteMeta(ref)
	}
	pattern := regexp.MustCompile(`(?i)(?:^|[^\w])(?:` + words + `)(?:\s*:\s*|\s+)(?:` + strings.Join(quoted, "|") + `)(?:$|[^\w-])`)
	return pattern.MatchString(body)
}
