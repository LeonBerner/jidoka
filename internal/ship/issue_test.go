package ship

import "testing"

func TestLinkIssueClosesTheIssueOnce(t *testing.T) {
	for _, test := range []struct {
		name, body, issue string
		toDefault         bool
		want              string
	}{
		{name: "no issue", body: "Fixes the export.\n", toDefault: true, want: "Fixes the export.\n"},
		{name: "an issue", body: "Fixes the export.\n", issue: "#12", toDefault: true, want: "Fixes the export.\n\nCloses #12\n"},
		{name: "an empty body", issue: "#12", toDefault: true, want: "Closes #12\n"},
		{name: "another repository", body: "B", issue: "owner/tracker#12", toDefault: true, want: "B\n\nCloses owner/tracker#12\n"},
		{name: "a Linear issue", body: "B", issue: "ENG-123", toDefault: true, want: "B\n\nFixes ENG-123\n"},
		{name: "a Linear issue into another branch", body: "B", issue: "ENG-123", want: "B\n\nFixes ENG-123\n"},
		{name: "another branch", body: "B", issue: "#12", want: "B\n\nPart of #12\n"},

		{name: "a body that closes it", body: "## Summary\n\nfixes: #12\n", issue: "#12", toDefault: true, want: "## Summary\n\nfixes: #12\n"},
		{name: "a body that closes it by its repository", body: "Resolves Owner/Repo#12.", issue: "#12", toDefault: true, want: "Resolves Owner/Repo#12."},
		{name: "a body that already has the line", body: "B\n\nCloses #12\n", issue: "#12", toDefault: true, want: "B\n\nCloses #12\n"},
		{name: "a body that closes it into another branch", body: "Closed #12", issue: "#12", want: "Closed #12"},
		{name: "a body that is part of it", body: "Part of #12", issue: "#12", want: "Part of #12"},
		{name: "a body that completes the Linear issue", body: "Completes eng-123", issue: "ENG-123", toDefault: true, want: "Completes eng-123"},

		{name: "a body that only mentions it", body: "See #12.", issue: "#12", toDefault: true, want: "See #12.\n\nCloses #12\n"},
		{name: "a body that closes another issue", body: "Closes #123", issue: "#12", toDefault: true, want: "Closes #123\n\nCloses #12\n"},
		{name: "a word that only ends in a keyword", body: "prefixes #12", issue: "#12", toDefault: true, want: "prefixes #12\n\nCloses #12\n"},
		{name: "a body that is only part of it, into the default branch", body: "Part of #12", issue: "#12", toDefault: true, want: "Part of #12\n\nCloses #12\n"},
		{name: "a body that closes another repository's issue", body: "Closes other/repo#12", issue: "#12", toDefault: true, want: "Closes other/repo#12\n\nCloses #12\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := LinkIssue(test.body, test.issue, "owner/repo", test.toDefault); got != test.want {
				t.Fatalf("LinkIssue =\n%q\nwant\n%q", got, test.want)
			}
		})
	}
}
