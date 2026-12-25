package examples_test

import (
	"bytes"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	docPath = regexp.MustCompile(`\b(docs/[\w./-]+\.md)(#[\w-]+)?`)
	// The server and the web app join a page to a constant with the name docs.
	siteLink = regexp.MustCompile(`(?:tsune\.dev/docs/|\$\{docs\}|docs \+ ")([\w./-]*[\w/-])(#[\w-]+)?`)
	splitRow = regexp.MustCompile(`"([\w./-]+\.md)": \{(?: reference: "([^"]+)",?)?(?: howItWorks: "([^"]+)")? \}`)
)

func TestDocLinksFromCodeResolve(t *testing.T) {
	root := repoRoot(t)
	out, err := exec.Command("git", "-C", root, "ls-files").Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	pages := sitePages(t, root)
	paths, links := 0, 0
	for _, name := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if !linksFromCode(name) {
			continue
		}
		content, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			continue // tracked, but deleted in this working tree
		}
		if bytes.IndexByte(content, 0) >= 0 {
			continue // a picture or a video
		}
		for _, m := range siteLink.FindAllStringSubmatch(string(content), -1) {
			links++
			page, ok := pages[m[1]]
			if !ok {
				t.Errorf("%s links to docs/%s on the site, which has no such page", name, m[1])
			} else if m[2] != "" && !collectAnchors(page)[m[2][1:]] {
				t.Errorf("%s links to docs/%s%s on the site, a heading that page does not have", name, m[1], m[2])
			}
		}
		if strings.Contains(name, "/fixtures/") {
			continue // a fixture names files that a job changed
		}
		for _, m := range docPath.FindAllStringSubmatch(string(content), -1) {
			paths++
			doc, err := os.ReadFile(filepath.Join(root, m[1]))
			if err != nil {
				t.Errorf("%s links to %s, which does not exist", name, m[1])
			} else if m[2] != "" && !collectAnchors(stripFencedCodeBlocks(string(doc)))[m[2][1:]] {
				t.Errorf("%s links to %s%s, a heading %s does not have", name, m[1], m[2], m[1])
			}
		}
	}
	if paths < 20 || links < 20 {
		t.Fatalf("found %d paths and %d site links from code to docs, which means a pattern no longer matches them", paths, links)
	}
}

func sitePages(t *testing.T, root string) map[string]string {
	t.Helper()
	read := func(name string) string {
		content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
	starts := map[string][]string{}
	for _, m := range splitRow.FindAllStringSubmatch(read("site/src/docs/split.js"), -1) {
		starts[m[1]] = m[2:]
	}
	if len(starts) < 10 {
		t.Fatalf("found %d split guides in site/src/docs/split.js, which means the pattern no longer matches them", len(starts))
	}
	published, _, found := strings.Cut(read("docs/README.md"), "\n## Work on Jidoka\n")
	if !found {
		t.Fatal("docs/README.md has no group Work on Jidoka, which the site leaves out")
	}
	pages := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^\| \[[^\]]+\]\(([^)]+\.md)\)`).FindAllStringSubmatch(published, -1) {
		file := path.Join("docs", m[1])
		address := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(file, "docs/"), ".md")) + "/"
		current, rest := address, stripFencedCodeBlocks(read(file))
		for i, heading := range starts[file] {
			if heading == "" {
				continue
			}
			before, after, found := strings.Cut(rest, "\n## "+heading+"\n")
			if !found {
				t.Fatalf("%s has no heading %q, where site/src/docs/split.js splits it", file, heading)
			}
			pages[current] = before
			current, rest = address+[]string{"reference/", "how-it-works/"}[i], "## "+heading+"\n"+after
		}
		pages[current] = rest
	}
	return pages
}

// The archtest files and most tests name pages that do not exist on purpose.
func linksFromCode(name string) bool {
	switch {
	case strings.HasSuffix(name, ".md"), name == "CHANGELOG.md":
		return false
	case strings.HasPrefix(name, "internal/archtest/"), strings.Contains(name, "/testdata/"):
		return false
	case strings.HasSuffix(name, "_test.go") && !strings.HasPrefix(name, "internal/controlplane/"):
		return false
	case name == "site/src/docs/guides.test.js":
		return false
	}
	return true
}
