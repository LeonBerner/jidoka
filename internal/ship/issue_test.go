package ship

import "testing"

func TestLinkIssue(t *testing.T) {
	for _, test := range []struct {
		name, body, issue string
		closes            bool
		want              string
	}{
		{name: "no issue", body: "Fixes the export.\n", closes: true, want: "Fixes the export.\n"},
		{name: "a forge issue", body: "Fixes the export.\n", issue: "#12", closes: true, want: "Fixes the export.\n\nCloses #12\n"},
		{name: "an issue in another repository", body: "Body", issue: "other/app#12", closes: true, want: "Body\n\nCloses other/app#12\n"},
		{name: "a Linear issue", body: "Body", issue: "ENG-123", closes: true, want: "Body\n\nFixes ENG-123\n"},
		{name: "an empty body", body: "", issue: "#12", closes: true, want: "Closes #12\n"},
		{name: "already closed with a colon", body: "Body\n\nfixes: #12\n", issue: "#12", closes: true, want: "Body\n\nfixes: #12\n"},
		{name: "already closed in any case", body: "RESOLVED #12.", issue: "#12", closes: true, want: "RESOLVED #12."},
		{name: "already closed by repository", body: "Closes Owner/Repo#12", issue: "#12", closes: true, want: "Closes Owner/Repo#12"},
		{name: "a closing word for another issue", body: "Closes #123", issue: "#12", closes: true, want: "Closes #123\n\nCloses #12\n"},
		{name: "a closing word in another repository", body: "Closes other/app#12", issue: "#12", closes: true, want: "Closes other/app#12\n\nCloses #12\n"},
		{name: "a mention is not a close", body: "See #12", issue: "#12", closes: true, want: "See #12\n\nCloses #12\n"},
		{name: "a word that only ends in a closing word", body: "Prefix #12", issue: "#12", closes: true, want: "Prefix #12\n\nCloses #12\n"},
		{name: "Linear's own closing words", body: "Completes ENG-123", issue: "ENG-123", closes: true, want: "Completes ENG-123"},
		{name: "another Linear issue", body: "Fixes ENG-1234", issue: "ENG-123", closes: true, want: "Fixes ENG-1234\n\nFixes ENG-123\n"},
		{name: "a base that is not the default", body: "Body", issue: "#12", want: "Body\n\nPart of #12\n"},
		{name: "a base that is not the default, with a closing line", body: "Closes #12", issue: "#12", want: "Closes #12\n\nPart of #12\n"},
		{name: "a base that is not the default, already linked", body: "Part of #12", issue: "#12", want: "Part of #12"},
		{name: "a Linear issue on a base that is not the default", body: "Body", issue: "ENG-123", want: "Body\n\nPart of ENG-123\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := LinkIssue(test.body, test.issue, "owner/repo", test.closes); got != test.want {
				t.Fatalf("LinkIssue(%q, %q) =\n%q\nwant\n%q", test.body, test.issue, got, test.want)
			}
		})
	}
}
