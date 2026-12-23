package ship

import (
	"strings"
	"testing"
)

func TestASecretIsFoundOnlyInWhatAPatchAdds(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(t *testing.T, repo string)
		want   []string
	}{
		{"in an added line", func(t *testing.T, repo string) {
			commitFiles(t, repo, map[string]string{"new.txt": "one\nkey " + leakedToken + "\n"})
		}, []string{"adds what looks like a GitHub token at new.txt:2"}},
		{"in a removed line only", func(t *testing.T, repo string) {
			run(t, repo, "rm", "--quiet", "old.env")
			run(t, repo, "commit", "--quiet", "-m", "Drop it")
		}, nil},
		{"in a commit message", func(t *testing.T, repo string) {
			run(t, repo, "commit", "--quiet", "--allow-empty", "-m", "Try it\n\nwith "+leakedToken)
			commitFiles(t, repo, map[string]string{"notes.txt": "one\n"})
		}, []string{"has what looks like a GitHub token in a commit message or a path"}},
		{"in a path", func(t *testing.T, repo string) {
			commitFiles(t, repo, map[string]string{leakedToken: "one\n"})
		}, []string{"has what looks like a GitHub token in a commit message or a path"}},
		{"a value of the run", func(t *testing.T, repo string) {
			commitFiles(t, repo, map[string]string{"app.txt": "x\nfirst-half\nsecond-half\n"})
		}, []string{"adds what looks like the value of MY_KEY at app.txt:2"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo := guardRepo(t)
			base := run(t, repo, "rev-parse", "HEAD")
			test.change(t, repo)
			patch := run(t, repo, "format-patch", "--stdout", "--binary", "--always", base+"..HEAD")
			wantFindings(t, SecretsInPatch(patch, []Secret{{"MY_KEY", "first-half\nsecond-half"}}), test.want...)
		})
	}
}

func TestEncodedBinaryDataIsNeverASecret(t *testing.T) {
	encoded := "z" + "-" + leakedToken
	patch := "diff --git a/a.png b/a.png\nnew file mode 100644\nGIT binary patch\nliteral 40\n" + encoded + "\n\nliteral 0\n\n"
	wantFindings(t, SecretsInPatch(patch, nil))
	after := patch + strings.ReplaceAll("diff --git a/NAME b/NAME\nnew file mode 100644\n", "NAME", leakedToken)
	wantFindings(t, SecretsInPatch(after, nil), "has what looks like a GitHub token in a commit message or a path")
}
