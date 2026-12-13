package ship

import "testing"

func TestAddIssueLinkEndsTheBodyWithTheIssuesLine(t *testing.T) {
	for _, test := range []struct {
		name, body, issue string
		closes            bool
		want              string
	}{
		{name: "no issue", body: "Fixes the export.\n", closes: true, want: "Fixes the export.\n"},
		{name: "an issue on the forge", body: "Fixes the export.\n", issue: "#12", closes: true, want: "Fixes the export.\n\nCloses #12\n"},
		{name: "an issue in another repository", body: "Fixes the export.", issue: "owner/other#12", closes: true, want: "Fixes the export.\n\nCloses owner/other#12\n"},
		{name: "a tracker issue", body: "Fixes the export.", issue: "ENG-123", closes: true, want: "Fixes the export.\n\nFixes ENG-123\n"},
		{name: "an empty body", issue: "#12", closes: true, want: "Closes #12\n"},
		{name: "another base branch", body: "Fixes the export.", issue: "#12", want: "Fixes the export.\n\nPart of #12\n"},
		{name: "another base branch, a tracker issue", body: "Fixes the export.", issue: "ENG-123", want: "Fixes the export.\n\nPart of ENG-123\n"},
		{name: "already closed with a colon", body: "## Summary\n\nfixes: #12\n", issue: "#12", closes: true, want: "## Summary\n\nfixes: #12\n"},
		{name: "already closed in a sentence", body: "This RESOLVES #12.", issue: "#12", closes: true, want: "This RESOLVES #12."},
		{name: "already closed by owner/repo", body: "Closed owner/repo#12", issue: "#12", closes: true, want: "Closed owner/repo#12"},
		{name: "already closed by Linear's words", body: "Implements eng-123", issue: "ENG-123", closes: true, want: "Implements eng-123"},
		{name: "already linked on another base", body: "Part of #12", issue: "#12", want: "Part of #12"},
		{name: "a closing line for another issue", body: "Closes #123\nCloses other/repo#12", issue: "#12", closes: true, want: "Closes #123\nCloses other/repo#12\n\nCloses #12\n"},
		{name: "a mention without a keyword", body: "See #12.", issue: "#12", closes: true, want: "See #12.\n\nCloses #12\n"},
		{name: "a keyword inside a word", body: "Prefixes #12", issue: "#12", closes: true, want: "Prefixes #12\n\nCloses #12\n"},
		{name: "a linking word when the merge should close", body: "Part of #12", issue: "#12", closes: true, want: "Part of #12\n\nCloses #12\n"},
		{name: "Linear's words do not close on the forge", body: "Implements #12", issue: "#12", closes: true, want: "Implements #12\n\nCloses #12\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := AddIssueLink(test.body, test.issue, "owner/repo", test.closes); got != test.want {
				t.Fatalf("AddIssueLink = %q, want %q", got, test.want)
			}
		})
	}
}
