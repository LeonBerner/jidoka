package factory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
