package examples_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// docLink matches a link from code to a doc. The link is a GitHub URL into the
// repository, or a path from the repository root. It can also be the docs base
// URL that the server and the web app join a page to.
var docLink = regexp.MustCompile(`blob/main/([\w./-]+\.md)(#[\w-]+)?|\$\{docs\}([\w./-]+\.md)(#[\w-]+)?|docs \+ "([\w./-]+\.md)(#[\w-]+)?"|\b(docs/[\w./-]+\.md)(#[\w-]+)?`)

// TestDocLinksFromCodeResolve checks each link from code, config and scripts
// to a doc. The web app and the server send people to these pages, so a moved
// page or a renamed heading must take its links with it.
func TestDocLinksFromCodeResolve(t *testing.T) {
	root := repoRoot(t)
	out, err := exec.Command("git", "-C", root, "ls-files").Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	anchors := map[string]map[string]bool{}
	checked := 0
	for _, name := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if !linksFromCode(name) {
			continue
		}
		content, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			continue // tracked, but deleted in this working tree
		}
		for _, m := range docLink.FindAllStringSubmatch(string(content), -1) {
			page, fragment := m[1], m[2]
			switch {
			case m[3] != "":
				page, fragment = "docs/"+m[3], m[4]
			case m[5] != "":
				page, fragment = "docs/"+m[5], m[6]
			case m[7] != "" && strings.Contains(name, "/fixtures/"):
				continue // a fixture's path to a file that a job changed
			case m[7] != "":
				page, fragment = m[7], m[8]
			}
			checked++
			doc, err := os.ReadFile(filepath.Join(root, page))
			if err != nil {
				t.Errorf("%s links to %s, which does not exist", name, page)
				continue
			}
			if fragment == "" {
				continue
			}
			if anchors[page] == nil {
				anchors[page] = collectAnchors(stripFencedCodeBlocks(string(doc)))
			}
			if !anchors[page][fragment[1:]] {
				t.Errorf("%s links to %s%s, a heading %s does not have", name, page, fragment, page)
			}
		}
	}
	if checked < 20 {
		t.Fatalf("found %d links from code to docs, which means the pattern no longer matches them", checked)
	}
}

// linksFromCode reports whether name is code, config or a script whose doc
// links point at real pages. Markdown has its own test. The archtest files and
// most tests name pages that do not exist on purpose.
func linksFromCode(name string) bool {
	switch {
	case strings.HasSuffix(name, ".md"), name == "CHANGELOG.md":
		return false
	case strings.HasPrefix(name, "internal/archtest/"), strings.Contains(name, "/testdata/"):
		return false
	case strings.HasSuffix(name, "_test.go") && !strings.HasPrefix(name, "internal/controlplane/"):
		return false
	}
	return true
}
