package ship

import "testing"

func TestLinkIssue(t *testing.T) {
	for _, test := range []struct {
		name, body string
		issue      IssueLink
		want       string
	}{
		{name: "no issue", body: "Body.\n", want: "Body.\n"},
		{name: "a forge issue", body: "Body.\n", issue: IssueLink{Ref: "#12", Closes: true}, want: "Body.\n\nCloses #12\n"},
		{name: "an empty body", issue: IssueLink{Ref: "#12", Closes: true}, want: "Closes #12\n"},
		{name: "another repository", body: "Body.", issue: IssueLink{Ref: "owner/other#12", Closes: true}, want: "Body.\n\nCloses owner/other#12\n"},
		{name: "a Linear issue", body: "Body.", issue: IssueLink{Ref: "ENG-123", Closes: true}, want: "Body.\n\nFixes ENG-123\n"},
		{name: "a Linear issue off the default branch", body: "Body.", issue: IssueLink{Ref: "ENG-123"}, want: "Body.\n\nFixes ENG-123\n"},
		{name: "off the default branch", body: "Body.", issue: IssueLink{Ref: "#12"}, want: "Body.\n\nPart of #12\n"},
		{name: "already closed with a colon", body: "Body.\n\nfixes: #12\n", issue: IssueLink{Ref: "#12", Closes: true}, want: "Body.\n\nfixes: #12\n"},
		{name: "already closed in capitals", body: "RESOLVED #12.", issue: IssueLink{Ref: "#12", Closes: true}, want: "RESOLVED #12."},
		{name: "already closed by its full name", body: "Closes owner/repo#12", issue: IssueLink{Ref: "#12", Repo: "owner/repo", Closes: true}, want: "Closes owner/repo#12"},
		{name: "already closed in Linear", body: "Body.\n\nCloses eng-123\n", issue: IssueLink{Ref: "ENG-123", Closes: true}, want: "Body.\n\nCloses eng-123\n"},
		{name: "a closing word for another issue", body: "Closes #123", issue: IssueLink{Ref: "#12", Closes: true}, want: "Closes #123\n\nCloses #12\n"},
		{name: "a closing word inside another word", body: "Prefixes #12", issue: IssueLink{Ref: "#12", Closes: true}, want: "Prefixes #12\n\nCloses #12\n"},
		{name: "a mention that does not close", body: "See #12.", issue: IssueLink{Ref: "#12", Closes: true}, want: "See #12.\n\nCloses #12\n"},
		{name: "a link that does not close", body: "Part of #12", issue: IssueLink{Ref: "#12", Closes: true}, want: "Part of #12\n\nCloses #12\n"},
		{name: "already linked off the default branch", body: "Refs #12", issue: IssueLink{Ref: "#12"}, want: "Refs #12"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := LinkIssue(test.body, test.issue); got != test.want {
				t.Fatalf("LinkIssue(%q) = %q, want %q", test.body, got, test.want)
			}
		})
	}
}
