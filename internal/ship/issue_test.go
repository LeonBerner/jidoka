package ship

import "testing"

// A pull request names its job's issue in words the forge and the tracker
// read, once, and a body that already does so keeps its own line.
func TestAddIssueLink(t *testing.T) {
	for _, test := range []struct {
		name, body, issue string
		closes            bool
		want              string
	}{
		{name: "no issue", body: "Body.\n", want: "Body.\n"},
		{name: "a forge issue", body: "Body.\n", issue: "#12", closes: true, want: "Body.\n\nCloses #12\n"},
		{name: "another repository's issue", body: "Body.", issue: "owner/other#12", closes: true, want: "Body.\n\nCloses owner/other#12\n"},
		{name: "a Linear issue", body: "Body.", issue: "ENG-123", closes: true, want: "Body.\n\nFixes ENG-123\n"},
		{name: "an empty body", issue: "#12", closes: true, want: "Closes #12\n"},
		{name: "a base that is not the default branch", body: "Body.", issue: "#12", want: "Body.\n\nPart of #12\n"},
		{name: "already closed with a colon", body: "Body.\n\nfixes: #12\n", issue: "#12", closes: true, want: "Body.\n\nfixes: #12\n"},
		{name: "already closed in a sentence", body: "This Resolves #12.", issue: "#12", closes: true, want: "This Resolves #12."},
		{name: "already fixes the Linear issue", body: "Closes ENG-123", issue: "ENG-123", closes: true, want: "Closes ENG-123"},
		{name: "a longer number is another issue", body: "Closes #123", issue: "#12", closes: true, want: "Closes #123\n\nCloses #12\n"},
		{name: "a longer identifier is another issue", body: "Fixes ENG-1234", issue: "ENG-123", closes: true, want: "Fixes ENG-1234\n\nFixes ENG-123\n"},
		{name: "a mention is not a link", body: "See #12.", issue: "#12", closes: true, want: "See #12.\n\nCloses #12\n"},
		{name: "a prefix is not a keyword", body: "prefixes #12", issue: "#12", closes: true, want: "prefixes #12\n\nCloses #12\n"},
		{name: "a closing word does not link off the default branch", body: "Closes #12", issue: "#12", want: "Closes #12\n\nPart of #12\n"},
		{name: "already part of", body: "part of #12", issue: "#12", want: "part of #12"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := AddIssueLink(test.body, test.issue, test.closes); got != test.want {
				t.Fatalf("AddIssueLink(%q, %q, %v) = %q, want %q", test.body, test.issue, test.closes, got, test.want)
			}
		})
	}
}
