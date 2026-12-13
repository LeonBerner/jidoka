package runnerv1

import (
	"fmt"
	"regexp"
)

// issueRef is the form of RunRequest.Issue: #12 or owner/repo#12 for an issue
// on the forge, or a tracker's identifier such as ENG-123.
var issueRef = regexp.MustCompile(`^(([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)?#[1-9][0-9]{0,9}|[A-Za-z][A-Za-z0-9]{0,15}-[1-9][0-9]{0,9})$`)

// ValidateIssue checks RunRequest.Issue. Empty is valid and means the job has
// no issue.
func ValidateIssue(ref string) error {
	if ref == "" || issueRef.MatchString(ref) {
		return nil
	}
	return fmt.Errorf("issue %q is not like #12, owner/repo#12 or ENG-123", ref)
}
