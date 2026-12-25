package examples_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	docPath = regexp.MustCompile(`\b(docs/[\w./-]+\.md)(#[\w-]+)?`)
	// The server and the web app join a guide to a constant with the name docs.
	joinedLink = regexp.MustCompile(`(?:\$\{docs\}|docs \+ ")([\w./-]+)(#[\w-]+)?`)
	gitHubLink = regexp.MustCompile(`github\.com/LeonBerner/tsune/blob/main/([\w./-]*\w)(#[\w-]+)?`)
	// The site has no guides (ADR 0036), and a link to the old name or to another branch is not checked.
	wrongLink = regexp.MustCompile(`tsune\.dev/docs|github\.com/LeonBerner/(?:jidoka/(?:blob|tree)|tsune/tree)/[\w./-]*`)
)

func TestDocLinksFromCodeResolve(t *testing.T) {
	root := repoRoot(t)
	out, err := exec.Command("git", "-C", root, "ls-files").Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	paths, links := 0, 0
	check := func(name, file, anchor string) {
		doc, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			t.Errorf("%s links to %s, which does not exist", name, file)
		} else if anchor != "" && !collectAnchors(stripFencedCodeBlocks(string(doc)))[anchor[1:]] {
			t.Errorf("%s links to %s%s, a heading %s does not have", name, file, anchor, file)
		}
	}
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
		for _, link := range wrongLink.FindAllString(string(content), -1) {
			t.Errorf("%s links to %s: link to the guide at github.com/LeonBerner/tsune/blob/main", name, link)
		}
		for _, m := range joinedLink.FindAllStringSubmatch(string(content), -1) {
			links++
			check(name, "docs/"+m[1], m[2])
		}
		for _, m := range gitHubLink.FindAllStringSubmatch(string(content), -1) {
			if m[1] == "docs" {
				continue // the constant itself
			}
			links++
			check(name, m[1], m[2])
		}
		if strings.Contains(name, "/fixtures/") {
			continue // a fixture names files that a job changed
		}
		for _, m := range docPath.FindAllStringSubmatch(string(content), -1) {
			paths++
			check(name, m[1], m[2])
		}
	}
	if paths < 20 || links < 20 {
		t.Fatalf("found %d paths and %d links to GitHub from code to docs, which means a pattern no longer matches them", paths, links)
	}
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
	}
	return true
}
