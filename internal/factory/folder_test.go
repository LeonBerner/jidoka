package factory

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestTwoFilesThatDifferOnlyInCaseAreRefused(t *testing.T) {
	const skill = "---\nname: core\ndescription: Read first.\n---\nStart.\n"
	for _, test := range []struct {
		name  string
		files map[string]string
		both  [2]string
	}{
		{"prompts", map[string]string{"prompts/Merge-Policy.md": "Allow.\n", "prompts/merge-policy.md": "Refuse.\n"}, [2]string{"prompts/Merge-Policy.md", "prompts/merge-policy.md"}},
		{"agents", map[string]string{"agents/Implement.md": workAgent, "agents/implement.md": workAgent}, [2]string{"agents/Implement.md", "agents/implement.md"}},
		{"pipelines", map[string]string{"pipelines/Default.yaml": defaultPipeline}, [2]string{"pipelines/Default.yaml", "pipelines/default.yaml"}},
		{"scripts", map[string]string{"scripts/check.sh": "true\n", "scripts/check.SH": "false\n"}, [2]string{"scripts/check.SH", "scripts/check.sh"}},
		{"automations", map[string]string{"automations/nightly.md": nightly, "automations/Nightly.md": nightly}, [2]string{"automations/Nightly.md", "automations/nightly.md"}},
		{"files of a skill", map[string]string{"skills/core/SKILL.md": skill, "skills/core/notes.md": "One.\n", "skills/core/Notes.md": "Two.\n"}, [2]string{"skills/core/Notes.md", "skills/core/notes.md"}},
		{"files of an overlay", map[string]string{"projects/owner/app/prompts/house.md": "One.\n", "projects/owner/app/prompts/House.md": "Two.\n"}, [2]string{"projects/owner/app/prompts/House.md", "projects/owner/app/prompts/house.md"}},
		{"an overlay and a shared prompt", map[string]string{"prompts/rules.md": "Shared.\n", "projects/owner/app/prompts/Rules.md": "Ours.\n"}, [2]string{"projects/owner/app/prompts/Rules.md", "prompts/rules.md"}},
		{"an overlay and a shared skill", map[string]string{"skills/core/SKILL.md": skill, "projects/owner/app/skills/Core/SKILL.md": strings.Replace(skill, "name: core", "name: Core", 1)}, [2]string{"projects/owner/app/skills/Core/SKILL.md", "skills/core/SKILL.md"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			files := validFactory()
			maps.Copy(files, test.files)
			_, err := FromSources(files)
			for _, path := range test.both {
				if err == nil || !strings.Contains(err.Error(), path) {
					t.Errorf("err = %v, want it to name %s", err, path)
				}
			}
		})
	}
}

func TestAFileOfTheFolderInAnotherCaseThanTheBuiltInOneIsRefused(t *testing.T) {
	for _, test := range []struct{ path, body, builtIn string }{
		{"prompts/Rules.md", "Our rules.\n", "prompts/rules.md"},
		{"agents/Review.md", builtInAgent, "agents/review.md"},
		{"pipelines/Default.yaml", "description: Ours.\nsteps:\n  - name: a\n    run: true\n", "pipelines/default.yaml"},
		{"projects/owner/app/prompts/Rules.md", "Our rules.\n", "prompts/rules.md"},
	} {
		_, err := LoadOver(builtInFiles(), Folder{Path: writeFiles(t, map[string]string{test.path: test.body})})
		if err == nil || !strings.Contains(err.Error(), test.path) || !strings.Contains(err.Error(), test.builtIn) {
			t.Errorf("err = %v, want it to name %s and %s", err, test.path, test.builtIn)
		}
	}
}

func TestAnOverlaySkillThatReplacesTheSharedOneCanNameItsFilesInAnotherCase(t *testing.T) {
	files := validFactory()
	files["skills/core/SKILL.md"] = "---\nname: core\ndescription: Read first.\n---\nStart.\n"
	files["skills/core/notes.md"] = "Shared.\n"
	files["projects/owner/app/skills/core/SKILL.md"] = files["skills/core/SKILL.md"]
	files["projects/owner/app/skills/core/Notes.md"] = "Ours.\n"
	if _, err := FromSources(files); err != nil {
		t.Fatalf("err = %v, want no error, because no run gets both files", err)
	}
}

func TestAFileOfTheFolderThatNothingReadsIsAnErrorBesideTheRest(t *testing.T) {
	for _, test := range []struct{ path, want string }{
		{"pipelines/default.yml", "pipelines/default.yml"},
		{"prompts/merge-policy.markdown", "prompts/merge-policy.markdown"},
		{"prompts/rules.md~", "prompts/rules.md~"},
		{"agents/implement.md.bak", "agents/implement.md.bak"},
		{"automations/nightly.yaml", "automations/nightly.yaml"},
		{"prompts/sub/x.md", "prompts/sub"},
		{"agents/sub/x.md", "agents/sub"},
		{"scripts/lib/x.sh", "scripts/lib"},
		{"skills/core.md", "skills/core.md"},
		{"projects/rules.md", "projects/rules.md"},
		{"merge-policy.md", "merge-policy.md"},
		{"price.yaml", "price.yaml"},
		{"prompt/rules.md", "prompt"},
		{"Prompts/rules.md", "Prompts"},
		{"docs/policy.md", "docs"},
		{"LICENSES/policy.md", "LICENSES"},
	} {
		t.Run(test.path, func(t *testing.T) {
			files := map[string]string{test.path: "Ours.\n", "agents/review.md": builtInAgent}
			directory := writeFiles(t, files)
			if _, err := LoadOver(builtInFiles(), Folder{Path: directory}); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("LoadOver err = %v, want it to name %s", err, test.want)
			}
			layers, err := ReadLayers(builtInFiles(), Folder{Path: directory})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("ReadLayers err = %v, want it to name %s", err, test.want)
			}
			if _, found := layers.Sources[test.path]; found {
				t.Errorf("%s is in effect", test.path)
			}
			if layers.Origins["agents/review.md"] != OriginFolder || layers.Sources["agents/review.md"] != builtInAgent || layers.Origins["scripts/checkout.sh"] != OriginProgram {
				t.Errorf("origins = %v, want the other files of the folder and the program", layers.Origins)
			}
		})
	}
}

func TestEachPartOfTheFolderWithAProblemIsNamedOnce(t *testing.T) {
	directory := writeFiles(t, map[string]string{
		"pipelines/default.yml": "x",
		"prompt/rules.md":       "x",
		"prompt/house.md":       "x",
		"agents/other.md":       builtInAgent,
	})
	if err := os.Symlink("other.md", filepath.Join(directory, "agents", "implement.md")); err != nil {
		t.Fatal(err)
	}
	_, err := ReadLayers(builtInFiles(), Folder{Path: directory})
	if err == nil {
		t.Fatal("a folder with three problems was read")
	}
	lines := strings.Split(strings.ReplaceAll(err.Error(), directory, "FOLDER"), "\n")
	for _, want := range []string{"pipelines/default.yml", "prompt", "agents/implement.md"} {
		named := slices.DeleteFunc(slices.Clone(lines), func(line string) bool {
			return !strings.Contains(strings.ReplaceAll(line, "prompts", ""), want)
		})
		if len(named) != 1 {
			t.Errorf("%d lines name %s, want 1: %q", len(named), want, lines)
		}
	}
}

func TestFilesThatPeopleKeepInTheFolderAreLeftOut(t *testing.T) {
	directory := writeFiles(t, map[string]string{
		"prompts/rules.md":                     "Our rules.\n",
		"README.md":                            "# Our factory\n",
		".DS_Store":                            "x",
		".gitignore":                           "x",
		".git/config":                          "x",
		".github/CODEOWNERS":                   "x",
		"agents/README.md":                     "# Our agents\n",
		"agents/.gitkeep":                      "",
		"pipelines/README.md":                  "# Our pipelines\n",
		"prompts/README.md":                    "# Our prompts\n",
		"prompts/.rules.md.swp":                "x",
		"prompts/.house.md":                    "x",
		"scripts/README.md":                    "# Our scripts\n",
		"scripts/.DS_Store":                    "x",
		"skills/README.md":                     "# Our skills\n",
		"skills/.git/config":                   "x",
		"skills/ours/SKILL.md":                 "---\nname: ours\ndescription: Ours.\n---\nStart.\n",
		"skills/ours/.DS_Store":                "x",
		"skills/ours/.env":                     "x",
		"skills/ours/README.md":                "# About this skill\n",
		"projects/README.md":                   "# Our projects\n",
		"projects/owner/app/README.md":         "# About this project\n",
		"projects/owner/app/prompts/README.md": "# Its prompts\n",
		"projects/owner/app/prompts/.DS_Store": "x",
		"projects/owner/app/skills/README.md":  "# Its skills\n",
		"automations/README.md":                "# Our automations\n",
		"automations/.gitkeep":                 "",
	})
	if err := WriteManifest(directory, Manifest{Files: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("person@machine.1234", filepath.Join(directory, "prompts", ".#rules.md")); err != nil {
		t.Fatal(err)
	}
	requireOrigins(t, over(t, builtInFiles(), directory), "prompts/rules.md", "skills/ours/SKILL.md", "skills/ours/README.md")
}

func TestFilesOfARepositoryAreLeftOutOnlyAtTheTop(t *testing.T) {
	for _, name := range []string{"LICENSE", "license", "LICENSE.md", "LICENSE.txt", "CODEOWNERS", "AGENTS.md", "CLAUDE.md", "Claude.md", "README", "README.rst", "Readme.md"} {
		if loaded, err := LoadOver(builtInFiles(), Folder{Path: writeFiles(t, map[string]string{name: "x"})}); err != nil {
			t.Errorf("%s at the top: %v", name, err)
		} else if len(loaded.Folder.Adds) != 0 {
			t.Errorf("%s is in effect: %v", name, loaded.Folder.Adds)
		}
		if strings.HasSuffix(name, ".md") {
			continue
		}
		if _, err := LoadOver(builtInFiles(), Folder{Path: writeFiles(t, map[string]string{"prompts/" + name: "x"})}); err == nil || !strings.Contains(err.Error(), "prompts/"+name) {
			t.Errorf("%s in prompts/: err = %v, want it named", name, err)
		}
	}
}

func TestReadLayersNeverShowsABuiltInFileThatTheFolderHasInAnotherCase(t *testing.T) {
	linked := t.TempDir()
	if err := os.Mkdir(filepath.Join(linked, "prompts"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("gone.md", filepath.Join(linked, "prompts", "Rules.md")); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, directory string
		want            []string
	}{
		{"a file that it can read", writeFiles(t, map[string]string{"prompts/Rules.md": "Ours.\n"}), []string{"prompts/Rules.md and prompts/rules.md"}},
		{"a file that it cannot read", linked, []string{"prompts/Rules.md"}},
		{"a folder", writeFiles(t, map[string]string{"Prompts/rules.md": "Ours.\n"}), []string{"Prompts: "}},
		{"beside a wrong name", writeFiles(t, map[string]string{"prompts/Rules.md": "Ours.\n", "pipelines/default.yml": "x"}), []string{"prompts/Rules.md and prompts/rules.md", "pipelines/default.yml"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			layers, err := ReadLayers(builtInFiles(), Folder{Path: test.directory})
			for _, want := range test.want {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("err = %v, want it to name %s", err, want)
				}
			}
			if origin, found := layers.Origins["prompts/rules.md"]; found {
				t.Errorf("prompts/rules.md comes from the %s, want it left out", origin)
			}
			if layers.Origins["pipelines/default.yaml"] != OriginProgram {
				t.Error("the other built-in files are gone")
			}
		})
	}
}

func TestAProblemWithANameSaysWhichNamesAreValid(t *testing.T) {
	for path, want := range map[string]string{
		"prompt/rules.md":     "agents/, automations/, pipelines/, prices.yaml, projects/, prompts/, scripts/, skills/",
		"agents/two words.md": "agents/two words.md: invalid file name: use letters, digits, - and _",
		"scripts/two words":   "scripts/two words: invalid file name: use letters, digits, dots, - and _",
	} {
		if _, err := ReadLayers(builtInFiles(), Folder{Path: writeFiles(t, map[string]string{path: "x"})}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", path, err, want)
		}
	}
	missing := Folder{Path: filepath.Join(t.TempDir(), "factory"), NamedBy: "server.factory"}
	if _, err := ReadLayers(builtInFiles(), missing); err == nil || !strings.Contains(err.Error(), "correct the path or create the folder, or remove server.factory") {
		t.Errorf("err = %v, want the path first", err)
	}
}

func TestOnlyANamedFolderMustExist(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "factory")
	if _, err := LoadOver(builtInFiles(), Folder{Path: missing}); err != nil {
		t.Errorf("a missing default folder: %v", err)
	}
	for _, namedBy := range []string{"server.factory", "--dir"} {
		layers, err := ReadLayers(builtInFiles(), Folder{Path: missing, NamedBy: namedBy})
		if err == nil || !strings.Contains(err.Error(), missing+" does not exist") || !strings.Contains(err.Error(), namedBy) || len(layers.Sources) != 0 {
			t.Errorf("a missing folder that %s names: %d files, err = %v", namedBy, len(layers.Sources), err)
		}
	}
}

type leavingFiles struct {
	fs.FS
	leave func()
}

func (f leavingFiles) Open(name string) (fs.File, error) {
	f.leave()
	return f.FS.Open(name)
}

func TestANamedFolderThatDisappearsNeverLeavesTheBuiltInFiles(t *testing.T) {
	directory := writeFiles(t, map[string]string{"prompts/rules.md": "Our rules.\n"})
	builtIn := leavingFiles{builtInFiles(), sync.OnceFunc(func() {
		if err := os.RemoveAll(directory); err != nil {
			t.Error(err)
		}
	})}
	layers, err := ReadLayers(builtIn, Folder{Path: directory, NamedBy: "server.factory"})
	if err == nil && layers.Sources["prompts/rules.md"] != "Our rules.\n" {
		t.Fatalf("rules = %q with no error, want the person's rules or an error", layers.Sources["prompts/rules.md"])
	}
}

func TestALoadSaysWhatTheFolderReplacesAndAdds(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "factory")
	empty := t.TempDir()
	ours := writeFiles(t, map[string]string{
		"README.md":           "# Ours\n",
		"scripts/checkout.sh": "#!/bin/sh\necho built in\n",
		"prompts/rules.md":    "Our rules.\n",
		"prompts/house.md":    "House rules.\n",
		"agents/architect.md": builtInAgent,
	})
	for _, want := range []FolderFiles{
		{Path: missing},
		{Path: empty, Exists: true},
		{Path: ours, Exists: true, Replaces: []string{"prompts/rules.md", "scripts/checkout.sh"}, Adds: []string{"agents/architect.md", "prompts/house.md"}},
	} {
		got := over(t, builtInFiles(), want.Path).Folder
		if got.Path != want.Path || got.Exists != want.Exists || !slices.Equal(got.Replaces, want.Replaces) || !slices.Equal(got.Adds, want.Adds) {
			t.Errorf("folder = %+v, want %+v", got, want)
		}
	}
}
