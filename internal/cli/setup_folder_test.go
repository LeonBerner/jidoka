package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupNeverSaysThatFilesAreInEffectWhenTheirNamesDoNotLoad(t *testing.T) {
	for _, test := range []struct{ name, path, problem string }{
		{"a prompt in another case", "prompts/Rules.md", "prompts/Rules.md and prompts/rules.md differ only in case"},
		{"an overlay in another case", "projects/owner/app/prompts/Rules.md", "projects/owner/app/prompts/Rules.md and prompts/rules.md differ only in case"},
		{"another extension", "prompts/rules.markdown", "prompts/rules.markdown: nothing reads this name"},
	} {
		t.Run(test.name, func(t *testing.T) {
			folderWith(t, map[string]string{test.path: "Our rules.\n"})
			for _, args := range [][]string{{"show"}, {"diff"}, {"show", "agents/implement.md"}, {"diff", "agents/implement.md"}} {
				var both bytes.Buffer
				exitCode := Execute(t.Context(), append([]string{"setup"}, args...), strings.NewReader(""), &both, &both, "test")
				if exitCode != 1 || !strings.HasPrefix(both.String(), "tsune: the factory does not load:\n"+test.problem) || strings.Contains(both.String(), "files in effect") {
					t.Errorf("setup %q exits %d and prints\n%s\nwant exit 1, and the problem before the files", args, exitCode, both.String())
				}
				if !strings.HasSuffix(both.String(), "tsune: fix the factory folder, because Tsune does not start or reload with it\n") {
					t.Errorf("setup %q does not end with the problem:\n%s", args, both.String())
				}
			}
			requireRefusal(t, 1, []string{"check"}, test.problem)
		})
	}
}

func TestSetupNeverShowsABuiltInFileForOneInAnotherCase(t *testing.T) {
	folderWith(t, map[string]string{"prompts/Rules.md": "Our rules.\n"})
	for _, command := range []string{"show", "diff"} {
		requireRefusal(t, 1, []string{command, "prompts/rules.md"}, "prompts/Rules.md and prompts/rules.md differ only in case")
		if _, stdout, _ := setup(t, command); strings.Contains(stdout, "prompts/rules.md") {
			t.Errorf("setup %s names the built-in file:\n%s", command, stdout)
		}
	}
}

func TestSetupWithAnEmptyDirDoesNotReadTheConfiguredFolder(t *testing.T) {
	folderWith(t, nil)
	for _, args := range [][]string{{"show"}, {"diff"}, {"check"}, {"eject", "prompts/rules.md"}} {
		requireRefusal(t, 2, append(args, "--dir", ""), "--dir", "does not exist")
	}
}

func TestSetupWithDirNeedsNoConfigExceptToCheck(t *testing.T) {
	directory := inTempDirectory(t)
	writeConfigFile(t, directory, "ours/prompts/rules.md", "Our rules.\n")
	requireSetup(t, "show", "--dir", "ours")
	requireSetup(t, "diff", "--dir", "ours")
	requireSetup(t, "eject", "agents/review.md", "--dir", "ours")
	requireRefusal(t, 2, []string{"check", "--dir", "ours"}, "no config.yaml")
}

func TestSetupExitsWith1WhenTheFolderIsAFile(t *testing.T) {
	_, folder := configured(t)
	if err := os.WriteFile(folder, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"show"}, {"diff"}, {"check"}, {"eject", "prompts/rules.md"}} {
		requireRefusal(t, 1, args, filepath.Base(folder))
	}
}
