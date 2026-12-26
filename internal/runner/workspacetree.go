package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const workspaceIndex = ".git/index"

// workspaceTree is the tree of all that git would commit now, without uncommitted
// submodule changes and nested repositories.
func workspaceTree(ctx context.Context, git workspaceGit) (string, error) {
	git, closeIndex, err := withIndexCopy(ctx, git)
	if err != nil {
		return "", err
	}
	defer closeIndex()
	same, _, err := changedFiles(ctx, git)
	if err != nil {
		return "", err
	}
	if err := git.withPaths(ctx, same, "update-index", "-z", "--assume-unchanged", "--stdin"); err != nil {
		return "", err
	}
	// git add refreshes the index, which runs git status inside each
	// submodule with that submodule's own config. Leaving submodules out
	// keeps it from running anything their config names.
	listed, err := git.output(ctx, "ls-files", "-z", "--stage")
	if err != nil {
		return "", err
	}
	add := []string{"add", "-A", "--", "."}
	for entry := range strings.SplitSeq(listed, "\x00") {
		if _, path, found := strings.Cut(entry, "\t"); found && strings.HasPrefix(entry, submoduleMode) {
			add = append(add, ":(exclude,literal)"+path)
		}
	}
	if err := git.run(ctx, nil, add...); err != nil {
		return "", err
	}
	if err := resetSubmodules(ctx, git); err != nil {
		return "", err
	}
	return git.output(ctx, "write-tree", "--missing-ok")
}

const submoduleMode = "160000 "

func resetSubmodules(ctx context.Context, git workspaceGit) error {
	changed, err := git.output(ctx, "diff-index", "--cached", "--raw", "--no-abbrev", "--no-renames", "--ignore-submodules=none", "-z", "HEAD")
	if err != nil {
		return err
	}
	var entries strings.Builder
	for _, change := range changedSubmodules(changed) {
		fmt.Fprintf(&entries, "%s %s\t%s\x00", change.oldMode, change.oldID, change.path)
	}
	if entries.Len() == 0 {
		return nil
	}
	return git.run(ctx, []byte(entries.String()), "update-index", "-z", "--index-info")
}

type submoduleChange struct{ oldMode, oldID, path string }

// changedSubmodules reads the raw form of git diff with -z.
func changedSubmodules(raw string) []submoduleChange {
	var changes []submoduleChange
	fields := strings.Split(raw, "\x00")
	for index := 0; index+1 < len(fields); index += 2 {
		// The form is ":<old mode> <new mode> <old ID> <new ID> <kind>".
		change := strings.Fields(strings.TrimPrefix(fields[index], ":"))
		if len(change) == 5 && strings.Contains(fields[index], submoduleMode) {
			changes = append(changes, submoduleChange{change[0], change[2], fields[index+1]})
		}
	}
	return changes
}

// emptySubmodules removes the files of each submodule that the checkout filled at
// another commit than tree has, because no gate showed them.
func emptySubmodules(ctx context.Context, git workspaceGit, tree string) error {
	compare := [][]string{
		{"diff-index", "--ignore-submodules=none", "--cached", tree},
		// With dirty, git compares only the commit, and runs nothing in the submodule.
		{"diff-files", "--ignore-submodules=dirty"},
	}
	if git.run(ctx, nil, "rev-parse", "--verify", "--quiet", "HEAD^{commit}") == nil {
		compare = append(compare, []string{"diff-tree", "--ignore-submodules=none", "-r", "HEAD", tree})
	}
	root, err := os.OpenRoot(git.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, args := range compare {
		args = append([]string{args[0], "--raw", "--no-abbrev", "--no-renames", "-z"}, args[1:]...)
		changed, err := git.output(ctx, args...)
		if err != nil {
			return err
		}
		for _, change := range changedSubmodules(changed) {
			if err := emptyFolder(root, change.path); err != nil {
				return err
			}
		}
	}
	return nil
}

func emptyFolder(root *os.Root, path string) error {
	if info, err := root.Lstat(path); err != nil || !info.IsDir() {
		return nil
	}
	folder, err := root.OpenRoot(path)
	if err != nil {
		return err
	}
	defer folder.Close()
	entries, err := fs.ReadDir(folder.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if folder.RemoveAll(entry.Name()) == nil {
			continue
		}
		makeWritable(folder)
		if err := folder.RemoveAll(entry.Name()); err != nil {
			return err
		}
	}
	return nil
}

// moveWorkspace leaves what the job did not commit as uncommitted, and removes
// each file that the gate did not save and git does not ignore.
func moveWorkspace(ctx context.Context, git workspaceGit, head, tree string) error {
	before, err := filteredFiles(ctx, git)
	if err != nil {
		return fmt.Errorf("read the attributes of the checkout: %w", err)
	}
	changed, err := settleFiltered(ctx, git)
	if err != nil {
		return fmt.Errorf("read the files of the checkout: %w", err)
	}
	for _, path := range changed {
		delete(before, path)
	}
	if err := emptySubmodules(ctx, git, tree); err != nil {
		return fmt.Errorf("empty the submodules of the checkout: %w", err)
	}
	move := func(args ...string) error {
		if err := git.run(ctx, nil, args...); err != nil {
			return fmt.Errorf("move the workspace to the saved change: %w", err)
		}
		if args[0] == "read-tree" {
			return trustIndex(git)
		}
		return nil
	}
	// Git reads the attributes from disk, so those of tree must be there first.
	for _, args := range [][]string{{"read-tree", "--reset", "-u", tree}, {"clean", "--quiet", "-d", "--force"}} {
		if err := move(args...); err != nil {
			return err
		}
	}
	if err := forgetConverted(ctx, git, before); err != nil {
		return fmt.Errorf("read the attributes of the saved change: %w", err)
	}
	for _, args := range [][]string{
		{"read-tree", "--reset", "-u", tree},
		{"update-ref", "HEAD", head},
		{"read-tree", "--reset", head},
	} {
		if err := move(args...); err != nil {
			return err
		}
	}
	return nil
}

// convertingAttributes decide how the bytes of a file on disk differ from those in
// git.
var convertingAttributes = []string{"filter", "text", "crlf", "eol", "working-tree-encoding", "ident"}

// filteredFiles gives, for each file that a filter wrote, the attributes in the
// index and those on disk, because git uses both.
func filteredFiles(ctx context.Context, git workspaceGit) (map[string]string, error) {
	if !git.hasFilters() {
		return nil, nil
	}
	paths, err := indexedFiles(ctx, git)
	if err != nil || len(paths) == 0 {
		return nil, err
	}
	attributes, unfiltered := map[string]string{}, map[string]bool{}
	for _, source := range [][]string{{"--cached"}, nil} {
		var listed strings.Builder
		args := slices.Concat([]string{"check-attr"}, source, []string{"-z", "--stdin"}, convertingAttributes)
		if err := git.runCommand(ctx, joinPaths(paths), &listed, args...); err != nil {
			return nil, err
		}
		fields := strings.Split(listed.String(), "\x00")
		for index := 0; index+2 < len(fields); index += 3 {
			path, name, value := fields[index], fields[index+1], fields[index+2]
			attributes[path] += name + "=" + value + "\x00"
			unfiltered[path] = unfiltered[path] || name == "filter" && !namesFilter(value)
		}
	}
	maps.DeleteFunc(attributes, func(path, _ string) bool { return unfiltered[path] })
	return attributes, nil
}

func namesFilter(value string) bool { return value != "unspecified" && value != "unset" }

// indexedFiles leaves out the submodules.
func indexedFiles(ctx context.Context, git workspaceGit) ([]string, error) {
	var listed strings.Builder
	err := git.runCommand(ctx, nil, &listed, "ls-files", "-z", "--stage")
	var paths []string
	for entry := range strings.SplitSeq(listed.String(), "\x00") {
		if _, path, found := strings.Cut(entry, "\t"); found && !strings.HasPrefix(entry, submoduleMode) {
			paths = append(paths, path)
		}
	}
	return paths, err
}

// forgetConverted drops from the index each file that git must write again, because
// the checkout wrote it with the attributes of another commit. A file that a filter
// wrote stays when it has the same attributes as before.
func forgetConverted(ctx context.Context, git workspaceGit, before map[string]string) error {
	after, err := filteredFiles(ctx, git)
	if err != nil {
		return err
	}
	paths, err := indexedFiles(ctx, git)
	if err != nil {
		return err
	}
	converted := slices.DeleteFunc(paths, func(path string) bool {
		attributes, ok := after[path]
		return ok && attributes == before[path]
	})
	if err := git.withPaths(ctx, converted, "update-index", "--force-remove", "-z", "--stdin"); err != nil {
		return err
	}
	return trustIndex(git)
}

// trustIndex makes the index newer than each file, so git keeps the files that a
// filter wrote and does not read them.
func trustIndex(git workspaceGit) error {
	if !git.hasFilters() {
		return nil
	}
	root, err := os.OpenRoot(git.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	later := time.Now().Add(indexLead)
	return root.Chtimes(workspaceIndex, later, later)
}

// settleFiltered lets git keep the files that a filter of the checkout wrote,
// such as those of Git LFS, and gives the other changed files.
func settleFiltered(ctx context.Context, git workspaceGit) ([]string, error) {
	if !git.hasFilters() {
		return nil, nil
	}
	copied, closeIndex, err := withIndexCopy(ctx, git)
	if err != nil {
		return nil, err
	}
	defer closeIndex()
	same, changed, err := changedFiles(ctx, copied)
	if err != nil || len(same) == 0 {
		return changed, err
	}
	return changed, trustIndex(git)
}

const indexLead = 2 * time.Second

// changedFiles gives in same the files that only look changed, because a filter
// wrote them and the runner runs no filter.
func changedFiles(ctx context.Context, git workspaceGit) (same, changed []string, err error) {
	if !git.hasFilters() {
		return nil, nil, nil
	}
	differ := func() ([]string, error) {
		var listed strings.Builder
		err := git.runCommand(ctx, nil, &listed, "diff-files", "-z", "--name-only", "--ignore-submodules=all")
		return strings.FieldsFunc(listed.String(), func(r rune) bool { return r == 0 }), err
	}
	found, err := differ()
	if err != nil || len(found) == 0 {
		return nil, nil, err
	}
	var attributes strings.Builder
	if err := git.runCommand(ctx, joinPaths(found), &attributes, "check-attr", "-z", "--stdin", "filter"); err != nil {
		return nil, nil, err
	}
	filtered := map[string]bool{}
	fields := strings.Split(attributes.String(), "\x00")
	for index := 0; index+2 < len(fields); index += 3 {
		filtered[fields[index]] = namesFilter(fields[index+2])
	}
	index := git.variable("GIT_INDEX_FILE")
	info, err := os.Lstat(index)
	if err != nil {
		return nil, nil, err
	}
	later := time.Now().Add(indexLead)
	if err := os.Chtimes(index, later, later); err != nil {
		return nil, nil, err
	}
	touched, err := differ()
	if err := errors.Join(err, os.Chtimes(index, info.ModTime(), info.ModTime())); err != nil {
		return nil, nil, err
	}
	for _, path := range touched {
		filtered[path] = false
	}
	for _, path := range found {
		if filtered[path] {
			same = append(same, path)
		} else {
			changed = append(changed, path)
		}
	}
	return same, changed, nil
}

// withIndexCopy keeps the time of the index, because git compares it with the
// times of the files.
func withIndexCopy(ctx context.Context, git workspaceGit) (workspaceGit, func(), error) {
	directory, err := os.MkdirTemp(git.tempDir(), "tsune-checkpoint-idx-*")
	if err != nil {
		return git, nil, err
	}
	remove := func() { _ = os.RemoveAll(directory) }
	index := filepath.Join(directory, "index")
	copyErr := copyFromWorkspace(git.dir, workspaceIndex, index)
	// Git writes there as the steps' user.
	if err := Chown(directory, git.user); err != nil {
		remove()
		return git, nil, err
	}
	git = git.withEnv("GIT_INDEX_FILE=" + index)
	if copyErr != nil {
		_ = os.Remove(index)
		if err := git.run(ctx, nil, "read-tree", "HEAD"); err != nil {
			remove()
			return git, nil, err
		}
	}
	return git, remove, nil
}

func copyFromWorkspace(workspace, name, target string) error {
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return err
	}
	defer root.Close()
	source, err := OpenRegular(root, name)
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return err
	}
	copied, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(copied, source)
	return errors.Join(err, copied.Close(), os.Chtimes(target, info.ModTime(), info.ModTime()))
}

func joinPaths(paths []string) []byte { return []byte(strings.Join(paths, "\x00") + "\x00") }
