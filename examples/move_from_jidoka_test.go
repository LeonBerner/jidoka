package examples_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/factory"
)

const (
	moveList     = "unedited.txt"
	moveManifest = "factory/manifest.yaml"
	jidokaConfig = "server:\n  listen: 127.0.0.1:7331\n  database: .jidoka/jobs.db\n  factory: factory\n  default_pipeline: default\n\ngithub:\n  handle: jidoka-bot\n"
)

func moveBlocks(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "move-from-jidoka.md"))
	if err != nil {
		t.Fatal(err)
	}
	page, _, found := strings.Cut(string(raw), "\n## Rename the environment variables\n")
	if !found {
		t.Fatal("the move page has no heading after the steps for the configuration folder")
	}
	var blocks []string
	last := 0
	for _, at := range regexp.MustCompile("(?s)```sh\n(.*?)```").FindAllStringSubmatchIndex(page, -1) {
		if block := page[at[2]:at[3]]; !strings.Contains(block, "sqlite3 ") && !strings.Contains(block, "state-before-move") {
			blocks, last = append(blocks, block), at[0]
		}
	}
	if diff := strings.Index(page, "tsune setup diff"); diff < 0 || diff > last {
		t.Error("the page deletes the manifest before the person looks at tsune setup diff")
	}
	return blocks
}

func filesUnder(t *testing.T, directory string) map[string]string {
	t.Helper()
	files := map[string]string{}
	root := os.DirFS(directory)
	if err := fs.WalkDir(root, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		body, err := fs.ReadFile(root, path)
		files[path] = string(body)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

func writeFilesUnder(t *testing.T, directory string, files map[string]string) {
	t.Helper()
	for path, body := range files {
		target := filepath.Join(directory, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func factoryFilesOf(files map[string]string) []string {
	var paths []string
	for path := range files {
		if strings.HasPrefix(path, "factory/") && path != moveManifest {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	return paths
}

func jidokaCopy(path string) string { return "The text of " + path + " in Jidoka.\n" }

func jidokaFolder(t *testing.T, dropped ...string) map[string]string {
	t.Helper()
	copies := slices.Clone(dropped)
	if err := fs.WalkDir(factory.Shipped(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			copies = append(copies, path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(copies)
	files := map[string]string{"config.yaml": jidokaConfig, ".gitignore": "/.jidoka/\n", ".jidoka/jobs.db": "The jobs.\n"}
	manifest := "# Written by jidoka init and jidoka factory upgrade.\nfiles:\n"
	for _, path := range copies {
		files["factory/"+path] = jidokaCopy(path)
		manifest += fmt.Sprintf("    %s: sha256:%x\n", path, sha256.Sum256([]byte(jidokaCopy(path))))
	}
	files[moveManifest] = manifest
	return files
}

func followMovePage(t *testing.T, before map[string]string, wantList, keep []string) (directory string) {
	t.Helper()
	parent := t.TempDir()
	directory = filepath.Join(parent, "installation")
	writeFilesUnder(t, directory, before)
	blocks := moveBlocks(t)
	copied, listed, deleted := false, false, false
	for index, block := range blocks {
		previous := filesUnder(t, directory)
		command := exec.CommandContext(t.Context(), "/bin/sh", "-e", "-c", block)
		command.Dir = directory
		command.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()}
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s\n%s", err, output, block)
		}
		now := filesUnder(t, directory)

		if !copied {
			everything := filesUnder(t, parent)
			for path, body := range before {
				if !slices.ContainsFunc(slices.Collect(maps.Keys(everything)), func(at string) bool {
					return !strings.HasPrefix(at, "installation/") && strings.HasSuffix(at, "/"+path) && everything[at] == body
				}) {
					t.Fatalf("the first command leaves no copy of %s outside the folder:\n%s", path, block)
				}
			}
			if !maps.Equal(now, before) {
				t.Fatalf("the first command changes the folder, and must only copy it:\n%s", block)
			}
			copied = true
			continue
		}

		if _, kept := now[moveManifest]; kept != (index < len(blocks)-1) {
			t.Fatalf("after command %d of %d, the manifest is there: %t, and only the last command may delete it:\n%s", index+1, len(blocks), kept, block)
		}
		text, hasList := now[moveList]
		switch {
		case !listed && hasList:
			listed = true
			if got := slices.Sorted(slices.Values(strings.Fields(text))); !slices.Equal(got, wantList) {
				t.Fatalf("the list has %q, want %q", got, wantList)
			}
			delete(now, moveList)
			if !maps.Equal(now, previous) {
				t.Fatalf("the command that makes the list changes the folder too:\n%s", block)
			}
			var left strings.Builder
			for line := range strings.Lines(text) {
				if !slices.Contains(keep, strings.TrimSpace(line)) {
					left.WriteString(line)
				}
			}
			writeFilesUnder(t, directory, map[string]string{moveList: left.String()})
		case listed && !deleted:
			deleted = true
			for _, path := range strings.Fields(previous[moveList]) {
				delete(previous, path)
			}
			delete(previous, moveList)
			delete(now, moveList)
			if !maps.Equal(now, previous) {
				t.Fatalf("the folder has %q, want each file but those of the list: %q", slices.Sorted(maps.Keys(now)), slices.Sorted(maps.Keys(previous)))
			}
		case !listed:
			for path := range previous {
				if _, found := now[path]; strings.HasPrefix(path, "factory/") && !found {
					t.Fatalf("a command deletes %s before the person saw a list:\n%s", path, block)
				}
			}
		}
	}
	if !deleted {
		t.Fatalf("the page has no command that writes %s and one after it that deletes the files in it", moveList)
	}
	if _, found := filesUnder(t, directory)[moveList]; found {
		t.Errorf("%s stays, and the next commit would have it", moveList)
	}
	return directory
}

func TestTheMovePageDeletesOnlyTheCopiesThatThePersonSawInTheList(t *testing.T) {
	dropped := []string{
		"agents/lessons-group.md", "agents/lessons-write.md", "agents/score.md",
		"pipelines/formal-verify.yaml", "pipelines/lessons.yaml", "pipelines/score.yaml", "scripts/lessons-write.sh",
	}
	const kept, edited, own = "agents/review.md", "prompts/rules.md", "pipelines/ours.yaml"
	before := jidokaFolder(t, dropped...)
	before["factory/"+edited] = "Our rules for Jidoka.\n"
	before["factory/"+own] = "description: Ours, for Jidoka.\n"
	want := map[string]string{edited: "Our rules for Tsune.\n", own: "description: Ours, for Tsune.\n"}
	for _, path := range append(dropped, kept) {
		want[path] = strings.ReplaceAll(jidokaCopy(path), "Jidoka", "Tsune")
	}
	list := slices.DeleteFunc(factoryFilesOf(before), func(path string) bool {
		short := strings.TrimPrefix(path, "factory/")
		_, stays := want[short]
		return stays && short != kept
	})

	directory := followMovePage(t, before, list, []string{"factory/" + kept})
	if got := filesUnder(t, filepath.Join(directory, "factory")); !maps.Equal(got, want) {
		t.Errorf("the folder has %q, want %q", got, want)
	}
}

func TestTheMovePageDeletesNothingWhenThePersonEditedEachCopy(t *testing.T) {
	before := jidokaFolder(t)
	copies := factoryFilesOf(before)
	for _, path := range copies {
		before[path] = "Ours. " + before[path]
	}
	directory := followMovePage(t, before, nil, nil)
	if got := factoryFilesOf(filesUnder(t, directory)); !slices.Equal(got, copies) {
		t.Errorf("the folder has %q, want each edited copy", got)
	}
}

func TestAFreshCloneOfAMovedFolderWithNoEditsLoads(t *testing.T) {
	for name, factoryLine := range map[string]string{
		"with the factory folder that jidoka init named": "  factory: factory\n",
		"with no factory folder named":                   "",
	} {
		t.Run(name, func(t *testing.T) {
			before := jidokaFolder(t)
			before["config.yaml"] = strings.Replace(jidokaConfig, "  factory: factory\n", factoryLine, 1)
			moved := followMovePage(t, before, factoryFilesOf(before), nil)

			clone := t.TempDir()
			tracked := filesUnder(t, moved)
			maps.DeleteFunc(tracked, func(path, _ string) bool { return strings.HasPrefix(path, "state/") })
			writeFilesUnder(t, clone, tracked)
			for where, directory := range map[string]string{"the moved folder": moved, "a clone of it": clone} {
				settings, err := config.LoadConfig(filepath.Join(directory, "config.yaml"))
				if err != nil {
					t.Fatalf("%s: %v", where, err)
				}
				if _, err := factory.LoadFor(settings.Server.FactoryFolder(), settings.Server.EffectiveDefaultPipeline(), settings.Repositories()); err != nil {
					t.Errorf("%s does not load: %v", where, err)
				}
			}
		})
	}
}

func TestTheMovePageKeepsAFactoryFolderWithAnotherName(t *testing.T) {
	const line = "  factory: factory-of-ours\n"
	before := jidokaFolder(t)
	before["config.yaml"] = strings.Replace(jidokaConfig, "  factory: factory\n", line, 1)
	directory := followMovePage(t, before, factoryFilesOf(before), nil)
	if got := filesUnder(t, directory)["config.yaml"]; !strings.Contains(got, line) {
		t.Errorf("config.yaml = %q, want %q to stay: the files of the person are in that folder", got, line)
	}
}

func TestTheMovePageRenamesTheStateFolderAndKeepsItOutOfGit(t *testing.T) {
	before := jidokaFolder(t)
	directory := followMovePage(t, before, factoryFilesOf(before), nil)
	if _, err := os.Lstat(filepath.Join(directory, ".jidoka")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the old state folder is still there: %v", err)
	}
	if got := filesUnder(t, directory)["state/jobs.db"]; got != before[".jidoka/jobs.db"] {
		t.Errorf("state/jobs.db = %q, want the database of the old state folder", got)
	}

	repository, home := t.TempDir(), t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		command := exec.CommandContext(t.Context(), "git", args...)
		command.Dir = directory
		command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_DIR=" + repository, "GIT_WORK_TREE=" + directory}
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %q: %v: %s", args, err, output)
		}
		return string(output)
	}
	git("init", "-q")
	git("add", "-A")
	staged := strings.Fields(git("diff", "--cached", "--name-only"))
	if !slices.Contains(staged, "config.yaml") {
		t.Fatalf("git stages %q, want config.yaml too", staged)
	}
	for _, path := range staged {
		if strings.HasPrefix(path, ".jidoka/") || strings.HasPrefix(path, "state/") {
			t.Errorf("git add -A stages %s, which can hold a secret", path)
		}
	}
}
