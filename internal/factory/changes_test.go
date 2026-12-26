package factory

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
)

func TestEjectRefusesANameThatTheFolderHasInAnotherCase(t *testing.T) {
	for _, theirs := range []string{"prompts/Rules.md", "Prompts/rules.md"} {
		t.Run(theirs, func(t *testing.T) {
			directory := writeFiles(t, map[string]string{theirs: "Our rules.\n"})
			_, err := Eject(builtInFiles(), Folder{Path: directory}, "prompts/rules.md")
			if err == nil || !strings.Contains(err.Error(), strings.TrimSuffix(theirs, "/rules.md")) || !strings.Contains(err.Error(), "only in case") {
				t.Errorf("err = %v, want it to name %s", err, theirs)
			}
			if body, err := os.ReadFile(filepath.Join(directory, theirs)); err != nil || string(body) != "Our rules.\n" {
				t.Errorf("%s = %q (%v) after a refused eject", theirs, body, err)
			}
			folder, file := filepath.Split(theirs)
			if entries, err := os.ReadDir(filepath.Join(directory, folder)); err != nil || len(entries) != 1 || entries[0].Name() != file {
				t.Errorf("a refused eject left %v (%v)", entries, err)
			}
		})
	}
}

func TestEjectRefusesAFileInPlaceOfAFolder(t *testing.T) {
	directory := writeFiles(t, map[string]string{"prompts": "Ours.\n"})
	if _, err := Eject(builtInFiles(), Folder{Path: directory}, "prompts/rules.md"); err == nil || !strings.Contains(err.Error(), "prompts in the factory folder is not a folder") {
		t.Errorf("err = %v, want it to name prompts", err)
	}
}

func TestAFileInAnotherCaseIsNeverComparedWithTheBuiltInOne(t *testing.T) {
	directory := writeFiles(t, map[string]string{"prompts/Rules.md": "Our rules.\n"})
	layers, err := ReadLayers(builtInFiles(), Folder{Path: directory})
	if err == nil {
		t.Fatal("two names that differ only in case were read with no error")
	}
	if !layers.CouldNotRead("prompts/rules.md") || layers.Change("prompts/rules.md") != "" || layers.Diff("prompts/rules.md") != "" {
		t.Errorf("the built-in file has the change %q and the diff %q, want neither", layers.Change("prompts/rules.md"), layers.Diff("prompts/rules.md"))
	}
	if layers.CouldNotRead("prompts/Rules.md") || layers.Change("prompts/Rules.md") != ChangeNew || layers.Diff("prompts/Rules.md") != "" {
		t.Errorf("the file of the person has the change %q and the diff %q, want a new file", layers.Change("prompts/Rules.md"), layers.Diff("prompts/Rules.md"))
	}
	if layers.CouldNotRead("prompts/gone.md") {
		t.Error("a name that is nowhere counts as one that the folder has")
	}
}

func namesIn(t *testing.T, directory string) []string {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func openRoot(t *testing.T, directory string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

func TestEjectSaysThatAFolderIsALink(t *testing.T) {
	directory := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(directory, "prompts")); err != nil {
		t.Fatal(err)
	}
	if _, err := Eject(builtInFiles(), Folder{Path: directory}, "prompts/rules.md"); err == nil || !strings.Contains(err.Error(), "prompts in the factory folder is a link") {
		t.Errorf("err = %v, want it to say that prompts is a link", err)
	}
}

func TestEjectRemovesWhatAKilledEjectLeft(t *testing.T) {
	left := "prompts/" + ejectPrefix + "ABC"
	directory := writeFiles(t, map[string]string{left: "Half a", "prompts/.keep": ""})
	if layers, err := ReadLayers(builtInFiles(), Folder{Path: directory}); err != nil || layers.Sources[left] != "" || layers.Origins["prompts/rules.md"] != OriginProgram {
		t.Errorf("an unfinished copy counts as a file: err = %v, origins = %v", err, layers.Origins)
	}
	if _, err := Eject(builtInFiles(), Folder{Path: directory}, "prompts/rules.md"); err != nil {
		t.Fatal(err)
	}
	if got := namesIn(t, filepath.Join(directory, "prompts")); !slices.Equal(got, []string{".keep", "rules.md"}) {
		t.Errorf("the folder has %q", got)
	}
}

func TestEjectGivesTheNameOnlyToACompleteCopy(t *testing.T) {
	directory := writeFiles(t, map[string]string{"prompts/.keep": ""})
	root := openRoot(t, directory)
	const body = "The whole file.\n"
	err := ejectFile(root, "prompts/rules.md", []byte(body), func(from, to string) error {
		if got, err := root.ReadFile(from); err != nil || string(got) != body {
			t.Errorf("the copy is %q (%v) before it gets its name", got, err)
		}
		if _, err := root.Lstat(to); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the name exists before the copy is complete (%v)", err)
		}
		return root.Link(from, to)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestEjectWorksOnADiskWithNoHardLinks(t *testing.T) {
	directory := writeFiles(t, map[string]string{"scripts/.keep": ""})
	noLinks := func(string, string) error { return syscall.ENOTSUP }
	if err := ejectFile(openRoot(t, directory), "scripts/check.sh", []byte("#!/bin/sh\n"), noLinks); err != nil {
		t.Fatal(err)
	}
	if got := namesIn(t, filepath.Join(directory, "scripts")); !slices.Equal(got, []string{".keep", "check.sh"}) {
		t.Errorf("the folder has %q", got)
	}
	if info, err := os.Stat(filepath.Join(directory, "scripts", "check.sh")); err != nil || info.Mode() != 0o700 {
		t.Errorf("the script has the mode %v (%v), want 700", info.Mode(), err)
	}
}

func TestEjectNeverReplacesAFileThatAppearsWhileItCopies(t *testing.T) {
	for name, linkError := range map[string]error{"links": nil, "no links": syscall.ENOTSUP} {
		t.Run(name, func(t *testing.T) {
			directory := writeFiles(t, map[string]string{"prompts/.keep": ""})
			root := openRoot(t, directory)
			err := ejectFile(root, "prompts/rules.md", []byte("Built in.\n"), func(from, to string) error {
				if err := root.WriteFile(to, []byte("Ours.\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if linkError != nil {
					return linkError
				}
				return root.Link(from, to)
			})
			if err == nil || !strings.Contains(err.Error(), "already exists") {
				t.Errorf("err = %v, want a refusal", err)
			}
			if body, err := root.ReadFile("prompts/rules.md"); err != nil || string(body) != "Ours.\n" {
				t.Errorf("the file of the person is %q (%v)", body, err)
			}
			if got := namesIn(t, filepath.Join(directory, "prompts")); !slices.Equal(got, []string{".keep", "rules.md"}) {
				t.Errorf("the folder has %q", got)
			}
		})
	}
}

func TestAFailedWriteLeavesNoFile(t *testing.T) {
	directory := t.TempDir()
	full := io.MultiReader(strings.NewReader("Half a"), iotest.ErrReader(syscall.ENOSPC))
	if err := writeNew(openRoot(t, directory), "rules.md", 0o600, full); !errors.Is(err, syscall.ENOSPC) {
		t.Errorf("err = %v, want the error of the disk", err)
	}
	if got := namesIn(t, directory); len(got) != 0 {
		t.Errorf("a failed write left %q", got)
	}
}

func TestANewlineInAFileNameNeverStartsANewLineInAProblem(t *testing.T) {
	const forged = "factory loads: 9 pipelines"
	for _, name := range []string{"x\n" + forged, "pipelines/x\n" + forged, "prompts/x\n" + forged + ".md", "skills/core/x\n" + forged, "projects/owner/x\n" + forged + "/prompts/rules.md"} {
		_, err := ReadLayers(builtInFiles(), Folder{Path: writeFiles(t, map[string]string{name: "x"})})
		if err == nil || strings.Contains(err.Error(), "\n") || !strings.Contains(err.Error(), forged) {
			t.Errorf("err = %q, want %q on one line", err, name)
		}
	}
}
