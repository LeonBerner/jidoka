package ship

import "testing"

// The line that links a pull request to its issue closes it on the forge
// ("Closes") and in a tracker ("Fixes"), only links it when the merge would
// not close it ("Part of"), and is never doubled.
func TestAddIssueLink(t *testing.T) {
	for _, test := range []struct {
		name, body, issue string
		closes            bool
		want              string
	}{
		{name: "no issue", body: "Fixes the export.\n", closes: true, want: "Fixes the export.\n"},
		{name: "forge issue", body: "Fixes the export.\n", issue: "#12", closes: true, want: "Fixes the export.\n\nCloses #12\n"},
		{name: "issue in another repository", body: "Body", issue: "owner/other#12", closes: true, want: "Body\n\nCloses owner/other#12\n"},
		{name: "tracker issue", body: "Body", issue: "ENG-123", closes: true, want: "Body\n\nFixes ENG-123\n"},
		{name: "not the default branch", body: "Body", issue: "#12", want: "Body\n\nPart of #12\n"},
		{name: "tracker issue not on the default branch", body: "Body", issue: "ENG-123", want: "Body\n\nPart of ENG-123\n"},
		{name: "empty body", issue: "#12", closes: true, want: "Closes #12\n"},
		{name: "already closes with a colon", body: "Body\n\nfixes: #12\n", issue: "#12", closes: true, want: "Body\n\nfixes: #12\n"},
		{name: "already closes in any case", body: "RESOLVED #12.", issue: "#12", closes: true, want: "RESOLVED #12."},
		{name: "already part of", body: "Part of #12", issue: "#12", want: "Part of #12"},
		{name: "already closes, not on the default branch", body: "Closes #12", issue: "#12", want: "Closes #12"},
		{name: "another issue", body: "Closes #123", issue: "#12", closes: true, want: "Closes #123\n\nCloses #12\n"},
		{name: "a word that only ends in a keyword", body: "Prefix #12", issue: "#12", closes: true, want: "Prefix #12\n\nCloses #12\n"},
		{name: "a mention without a keyword", body: "See #12", issue: "#12", closes: true, want: "See #12\n\nCloses #12\n"},
		{name: "a tracker's own word", body: "Implements ENG-123", issue: "ENG-123", closes: true, want: "Implements ENG-123"},
		{name: "a tracker word is no forge keyword", body: "Implements #12", issue: "#12", closes: true, want: "Implements #12\n\nCloses #12\n"},
		{name: "a longer tracker issue", body: "Fixes ENG-1234", issue: "ENG-123", closes: true, want: "Fixes ENG-1234\n\nFixes ENG-123\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := AddIssueLink(test.body, test.issue, test.closes); got != test.want {
				t.Fatalf("AddIssueLink(%q, %q, %v) =\n%q\nwant\n%q", test.body, test.issue, test.closes, got, test.want)
			}
		})
	}
}
