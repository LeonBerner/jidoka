package ship

import "testing"

func TestAPullRequestLinksTheIssueItsJobWorksOn(t *testing.T) {
	for _, test := range []struct {
		name, body, issue string
		notDefault        bool
		want              string
	}{
		{name: "no issue", body: "## Summary\n\nFixes the export.\n", want: "## Summary\n\nFixes the export.\n"},
		{name: "an issue", body: "## Summary\n\nFixes the export.\n", issue: "#12", want: "## Summary\n\nFixes the export.\n\nCloses #12\n"},
		{name: "an empty body", issue: "#12", want: "Closes #12\n"},
		{name: "an issue in another repository", body: "Body", issue: "owner/tracker#12", want: "Body\n\nCloses owner/tracker#12\n"},
		{name: "a body that already closes it", body: "Body\n\nfixes: #12\n", issue: "#12", want: "Body\n\nfixes: #12\n"},
		{name: "a keyword in any case", body: "RESOLVED #12.", issue: "#12", want: "RESOLVED #12."},
		{name: "a keyword for another issue", body: "Closes #123", issue: "#12", want: "Closes #123\n\nCloses #12\n"},
		{name: "a mention without a keyword", body: "See #12", issue: "#12", want: "See #12\n\nCloses #12\n"},
		{name: "a base that is not the default", body: "Body", issue: "#12", notDefault: true, want: "Body\n\nPart of #12\n"},
		{name: "a base that is not the default, linked already", body: "Part of #12", issue: "#12", notDefault: true, want: "Part of #12"},
		{name: "a Linear issue", body: "Body", issue: "ENG-123", want: "Body\n\nFixes ENG-123\n"},
		{name: "a Linear issue on another base", body: "Body", issue: "ENG-123", notDefault: true, want: "Body\n\nFixes ENG-123\n"},
		{name: "a Linear issue closed already", body: "Completes eng-123", issue: "ENG-123", want: "Completes eng-123"},
		{name: "a Linear issue with a longer number", body: "Fixes ENG-1234", issue: "ENG-123", want: "Fixes ENG-1234\n\nFixes ENG-123\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := AddIssueLink(test.body, test.issue, !test.notDefault); got != test.want {
				t.Fatalf("body =\n%q\nwant\n%q", got, test.want)
			}
		})
	}
}
