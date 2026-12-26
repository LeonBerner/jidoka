package ship

import (
	"fmt"
	"strings"
	"testing"
)

func texts(secrets []PatchSecret) []string {
	var found []string
	for _, secret := range secrets {
		found = append(found, secret.Finding)
	}
	return found
}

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
			wantFindings(t, texts(SecretsInPatch(patch, []Secret{{"MY_KEY", "first-half\nsecond-half"}})), test.want...)
		})
	}
}

func TestEncodedBinaryDataIsNeverASecret(t *testing.T) {
	encoded := "z" + "-" + leakedToken
	patch := "diff --git a/a.png b/a.png\nnew file mode 100644\nGIT binary patch\nliteral 40\n" + encoded + "\n\nliteral 0\n\n"
	wantFindings(t, texts(SecretsInPatch(patch, nil)))
	after := patch + strings.ReplaceAll("diff --git a/NAME b/NAME\nnew file mode 100644\n", "NAME", leakedToken)
	wantFindings(t, texts(SecretsInPatch(after, nil)), "has what looks like a GitHub token in a commit message or a path")
}

func TestTheHashOfASecretChangesWithWhatThePatchAdds(t *testing.T) {
	const key = "+-----BEGIN PRIVATE KEY-----\n+"
	hash := func(path, added string) string {
		t.Helper()
		lines := strings.Count(added, "\n")
		found := SecretsInPatch(fmt.Sprintf("diff --git a/%[1]s b/%[1]s\n--- /dev/null\n+++ b/%[1]s\n@@ -0,0 +1,%[2]d @@\n%[3]s", path, lines, added), nil)
		if len(found) == 0 {
			t.Fatalf("no secret in %q", added)
		}
		if strings.Contains(found[0].Hash, leakedToken) {
			t.Fatalf("the hash %q has the secret", found[0].Hash)
		}
		return found[0].Hash
	}
	first := hash("a.pem", key+"MIIabc\n")
	if again := hash("a.pem", key+"MIIabc\n"); again != first {
		t.Errorf("the same secret has two hashes")
	}
	for name, other := range map[string]string{
		"another file":  hash("b.pem", key+"MIIabc\n"),
		"another key":   hash("a.pem", key+"MIIxyz\n"),
		"another token": hash("a.pem", "+"+leakedToken+"\n"),
	} {
		if other == first {
			t.Errorf("%s has the same hash", name)
		}
	}
}

func TestAPersonAllowsTheSecretsThatTheGuardNames(t *testing.T) {
	other := "ghp_" + strings.Repeat("b2", 18)
	type commit struct{ message, file, body string }
	for name, test := range map[string]struct {
		commits []commit
		want    []string
	}{
		"two in one line":                  {[]commit{{"Work", "a.env", leakedToken + " " + other + "\n"}}, []string{"adds what looks like a GitHub token at a.env:1 (2 secrets)"}},
		"one twice in one line":            {[]commit{{"Work", "a.env", leakedToken + " " + leakedToken + "\n"}}, []string{"adds what looks like a GitHub token at a.env:1"}},
		"one that a later commit replaced": {[]commit{{"Work", "a.env", other + "\n"}, {"Work", "a.env", leakedToken + "\n"}}, []string{"adds what looks like a GitHub token at a.env:1", "adds what looks like a GitHub token at a.env:1 in commit FIRST"}},
		"two in one message":               {[]commit{{"Use " + leakedToken + "\n\nor " + other, "a", "1\n"}, {"Work", "a", "2\n"}}, []string{"has what looks like a GitHub token in the message of commit FIRST (2 secrets)"}},
		"in a path with a space":           {[]commit{{"Work", "a at b:1", leakedToken + "\n"}}, []string{"adds what looks like a GitHub token at a at b:1:1"}},
		"a value of the run":               {[]commit{{"Work", "a.env", "my-secret-value\n"}}, []string{"adds what looks like the value of MY_KEY at a.env:1"}},
	} {
		t.Run(name, func(t *testing.T) {
			repo := guardRepo(t)
			var patches []string
			var shas []string
			for _, commit := range test.commits {
				put(t, repo, map[string]string{commit.file: commit.body})
				run(t, repo, "commit", "--quiet", "-m", commit.message)
				patches = append(patches, run(t, repo, "format-patch", "--stdout", "--no-numbered", "-1")+"\n")
				shas = append(shas, shortSHA(run(t, repo, "rev-parse", "HEAD")))
			}
			guard := guardOf(repo, nil)
			guard.Secrets = []Secret{{"MY_KEY", "my-secret-value"}}
			got := findings(t, guard)
			for index := range test.want {
				test.want[index] = strings.Replace(test.want[index], "FIRST", shas[0], 1)
			}
			wantFindings(t, got, test.want...)
			hashes := map[string]bool{}
			for _, patch := range patches {
				for _, secret := range SecretsInPatch(patch, guard.Secrets) {
					hashes[secret.Hash] = true
				}
			}
			if named := NamedSecrets(patches, guard.Secrets, got, nil); len(hashes) == 0 || len(named) != len(hashes) {
				t.Errorf("the findings name %d of %d secrets", len(named), len(hashes))
			}
			if named := NamedSecrets(patches, guard.Secrets, got[1:], nil); len(named) != 0 {
				t.Errorf("without the first finding, the others name %d secrets", len(named))
			}
			var all []string
			for hash := range hashes {
				all = append(all, hash)
			}
			if named := NamedSecrets(patches, guard.Secrets, nil, all); len(named) != 0 {
				t.Errorf("the findings name %d secrets that a person allowed before", len(named))
			}
		})
	}
}

func TestAFindingNamesOnlyItsOwnPlace(t *testing.T) {
	patch := "diff --git a/a.env b/a.env\n--- /dev/null\n+++ b/a.env\n@@ -0,0 +1,1 @@\n+" + leakedToken + "\n"
	for name, finding := range map[string]string{
		"another file":   "adds what looks like a GitHub token at b.env:1",
		"another kind":   "adds what looks like a private key at a.env:1",
		"a longer path":  "adds what looks like a GitHub token at a.env:1:1",
		"no line":        "adds what looks like a GitHub token at a.env:",
		"other words":    "adds what looks like a GitHub token at a.env:1 and more",
		"another reason": "changes 900 files, over the limit of 300",
	} {
		if named := NamedSecrets([]string{patch}, nil, []string{finding}, nil); len(named) != 0 {
			t.Errorf("a finding about %s allows the secret", name)
		}
	}
	if named := NamedSecrets([]string{patch}, nil, []string{"adds what looks like a GitHub token at a.env:7"}, nil); len(named) != 1 {
		t.Errorf("the finding of the file allows %d secrets, want 1", len(named))
	}
}
