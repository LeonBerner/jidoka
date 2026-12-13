package ship

import "testing"

func TestAddIssueLinkClosesTheIssueOnce(t *testing.T) {
	const body = "## Summary\n\nFixes the export.\n"
	for _, test := range []struct {
		name, body, issue string
		defaultBase       bool
		want              string
	}{
		{name: "no issue", body: body, want: body, defaultBase: true},
		{name: "forge issue", body: body, issue: "#12", defaultBase: true, want: body + "\nCloses #12\n"},
		{name: "issue in another repository", body: body, issue: "other/tracker#12", defaultBase: true, want: body + "\nCloses other/tracker#12\n"},
		{name: "linear issue", body: body, issue: "ENG-123", defaultBase: true, want: body + "\nFixes ENG-123\n"},
		{name: "linear issue on another base", body: body, issue: "ENG-123", want: body + "\nFixes ENG-123\n"},
		{name: "another base", body: body, issue: "#12", want: body + "\nPart of #12\n"},
		{name: "empty body", issue: "#12", defaultBase: true, want: "Closes #12\n"},
		{name: "already closes", body: "Summary\n\nfixes: #12\n", issue: "#12", defaultBase: true, want: "Summary\n\nfixes: #12\n"},
		{name: "already closes in caps", body: "RESOLVED #12.", issue: "#12", defaultBase: true, want: "RESOLVED #12."},
		{name: "already closes by full name", body: "Closes owner/repo#12", issue: "#12", defaultBase: true, want: "Closes owner/repo#12"},
		{name: "already part of", body: "Part of #12", issue: "#12", want: "Part of #12"},
		{name: "already closes on another base", body: "Closes #12", issue: "#12", want: "Closes #12"},
		{name: "linear magic word", body: "Implements eng-123", issue: "ENG-123", defaultBase: true, want: "Implements eng-123"},
		{name: "another issue", body: "Closes #123\n", issue: "#12", defaultBase: true, want: "Closes #123\n\nCloses #12\n"},
		{name: "another linear issue", body: "Fixes ENG-1234\n", issue: "ENG-123", defaultBase: true, want: "Fixes ENG-1234\n\nFixes ENG-123\n"},
		{name: "mentioned only", body: "See #12 for context.\n", issue: "#12", defaultBase: true, want: "See #12 for context.\n\nCloses #12\n"},
		{name: "another repository's issue", body: "Closes other/repo#12\n", issue: "#12", defaultBase: true, want: "Closes other/repo#12\n\nCloses #12\n"},
		{name: "word inside another", body: "prefixes #12\n", issue: "#12", defaultBase: true, want: "prefixes #12\n\nCloses #12\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := AddIssueLink(test.body, test.issue, "owner/repo", test.defaultBase); got != test.want {
				t.Fatalf("body = %q, want %q", got, test.want)
			}
		})
	}
}
