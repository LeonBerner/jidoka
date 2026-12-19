package ship

import "testing"

func TestAPullRequestNamesTheIssueItsJobWorksOn(t *testing.T) {
	for name, test := range map[string]struct {
		body, issue string
		defaultBase bool
		want        string
	}{
		"no issue":                       {body: "Fixes the export.\n", defaultBase: true, want: "Fixes the export.\n"},
		"forge issue":                    {body: "Fixes the export.\n", issue: "#12", defaultBase: true, want: "Fixes the export.\n\nCloses #12\n"},
		"empty body":                     {issue: "#12", defaultBase: true, want: "Closes #12\n"},
		"issue in another repository":    {body: "Body", issue: "owner/other#12", defaultBase: true, want: "Body\n\nCloses owner/other#12\n"},
		"tracker issue":                  {body: "Body", issue: "ENG-123", defaultBase: true, want: "Body\n\nFixes ENG-123\n"},
		"tracker issue off default base": {body: "Body", issue: "ENG-123", want: "Body\n\nFixes ENG-123\n"},
		"base that is not the default":   {body: "Body", issue: "#12", want: "Body\n\nPart of #12\n"},
		"body that closes it already":    {body: "This fixes: #12.\n", issue: "#12", defaultBase: true, want: "This fixes: #12.\n"},
		"keyword in any case":            {body: "RESOLVED #12", issue: "#12", defaultBase: true, want: "RESOLVED #12"},
		"tracker issue closed already":   {body: "Closes eng-123", issue: "ENG-123", defaultBase: true, want: "Closes eng-123"},
		"body that closes another issue": {body: "Closes #123", issue: "#12", defaultBase: true, want: "Closes #123\n\nCloses #12\n"},
		"body that only mentions it":     {body: "See #12", issue: "#12", defaultBase: true, want: "See #12\n\nCloses #12\n"},
		"keyword inside a word":          {body: "Prefixes #12", issue: "#12", defaultBase: true, want: "Prefixes #12\n\nCloses #12\n"},
		"body that is part of it":        {body: "Part of #12", issue: "#12", want: "Part of #12"},
		"closed off default base":        {body: "Closes #12", issue: "#12", want: "Closes #12"},
		"part of it on the default base": {body: "Part of #12", issue: "#12", defaultBase: true, want: "Part of #12\n\nCloses #12\n"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := AddIssue(test.body, test.issue, test.defaultBase); got != test.want {
				t.Fatalf("body = %q, want %q", got, test.want)
			}
		})
	}
}

func TestAPullRequestThatIsPartOfAnIssueNeverClosesIt(t *testing.T) {
	for name, test := range map[string]struct {
		body, issue, want string
	}{
		"no issue":                      {body: "Body\n", want: "Body\n"},
		"issue in the home":             {body: "Adds the field.\n", issue: "acme/home#12", want: "Adds the field.\n\nPart of acme/home#12\n"},
		"empty body":                    {issue: "#12", want: "Part of #12\n"},
		"tracker issue":                 {body: "Body", issue: "ENG-123", want: "Body\n\nPart of ENG-123\n"},
		"part of it already":            {body: "Part of: acme/home#12", issue: "acme/home#12", want: "Part of: acme/home#12"},
		"agent wrote closes":            {body: "Closes acme/home#12\n", issue: "acme/home#12", want: "Part of acme/home#12\n"},
		"agent wrote a keyword in case": {body: "This FIXES: acme/home#12.", issue: "acme/home#12", want: "This Part of acme/home#12."},
		"closes another issue":          {body: "Closes #4", issue: "acme/home#12", want: "Closes #4\n\nPart of acme/home#12\n"},
		"closes a longer number":        {body: "Closes acme/home#123", issue: "acme/home#12", want: "Closes acme/home#123\n\nPart of acme/home#12\n"},
		"keyword inside a word":         {body: "Prefixes acme/home#12", issue: "acme/home#12", want: "Prefixes acme/home#12\n\nPart of acme/home#12\n"},
		"tracker issue closed":          {body: "Fixes eng-123", issue: "ENG-123", want: "Part of eng-123"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := AddPartOf(test.body, test.issue); got != test.want {
				t.Fatalf("body = %q, want %q", got, test.want)
			}
		})
	}
}

func TestALinkedJobsPullRequestLinksTheJobThatStartedIt(t *testing.T) {
	link := "https://jidoka.example.com/#/jobs/j_0123456789abcdef"
	want := "Body\n\nLinked job of [j_0123456789abcdef](" + link + "), which lists every pull request of this work.\n"
	if got := AddParentJob("Body\n", "j_0123456789abcdef", link); got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
	for name, test := range map[string]struct{ parent, link string }{
		"no parent":        {link: link},
		"no public URL":    {parent: "j_0123456789abcdef"},
		"link that breaks": {parent: "j_0123456789abcdef", link: "https://x/(y)"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := AddParentJob("Body\n", test.parent, test.link); got != "Body\n" {
				t.Fatalf("body = %q", got)
			}
		})
	}
}
