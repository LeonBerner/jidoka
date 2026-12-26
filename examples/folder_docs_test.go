package examples_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestNoPageTellsAPersonToDeleteTheFolderOfTsune(t *testing.T) {
	deletes := regexp.MustCompile("(?i)\\b(delete|remove|rm)\\b[^.]*(`~/\\.tsune/?`|~/\\.tsune/?( |$))")
	root := repoRoot(t)
	pages, err := filepath.Glob(filepath.Join(root, "docs", "*.md"))
	if err != nil || len(pages) == 0 {
		t.Fatalf("pages = %q, err = %v", pages, err)
	}
	for _, path := range append(pages, filepath.Join(root, "README.md"), filepath.Join(root, "SECURITY.md")) {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, sentence := range strings.Split(strings.Join(strings.Fields(string(body)), " "), ". ") {
			if deletes.MatchString(sentence) {
				t.Errorf("%s tells a person to delete the folder, which can hold their jobs: %s", filepath.Base(path), sentence)
			}
		}
	}
}

func sectionOf(t *testing.T, page, heading string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", page))
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(body), "\n"+heading+"\n")
	if !found {
		t.Fatalf("%s has no heading %q", page, heading)
	}
	level, _, _ := strings.Cut(heading, " ")
	section, _, _ = strings.Cut(section, "\n"+level+" ")
	return section
}

func TestTheTokenOfARunnerInTheClusterComesBeforeTheSecretThatHoldsIt(t *testing.T) {
	section := sectionOf(t, "runners.md", "### Run the runner in the cluster")
	makes, needs := strings.Index(section, "-- tsune token create "), strings.Index(section, "`tsune-runner-token`")
	if makes < 0 || needs < 0 || makes > needs {
		t.Errorf("the page makes the token at %d and puts it into the Secret at %d, want the token first", makes, needs)
	}
}
