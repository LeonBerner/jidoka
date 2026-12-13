package runnerv1

import "testing"

func TestValidateIssueTakesAnIssueReferenceOrNothing(t *testing.T) {
	for _, ref := range []string{"", "#12", "owner/repo#12", "my.org/re_po-2#7", "ENG-123", "a1-9"} {
		if err := ValidateIssue(ref); err != nil {
			t.Errorf("ValidateIssue(%q) = %v", ref, err)
		}
	}
	for _, ref := range []string{"12", "#0", "#", "#12 ", "owner#12", "a/b/c#12", "ENG-", "-123", "ENG-0", "#12\nCloses #13", "owner/repo#12\x00"} {
		if err := ValidateIssue(ref); err == nil {
			t.Errorf("ValidateIssue(%q) = nil", ref)
		}
	}
}
