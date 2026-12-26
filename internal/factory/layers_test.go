package factory

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

const (
	builtInAgent = "---\nharness: claude\n---\nMake the change.\n"
	builtInSkill = "---\nname: core\ndescription: Read first.\n---\nStart with a [playbook](playbooks/feature.md).\n"
)

func builtInFiles() fstest.MapFS {
	files := fstest.MapFS{}
	for path, body := range map[string]string{
		"agents/implement.md":              builtInAgent,
		"agents/review.md":                 "---\nharness: codex\n---\nReview the branch.\n",
		"pipelines/default.yaml":           "description: Built in.\nsteps:\n  - name: checkout\n    run: checkout.sh\n  - name: implement\n    agent: implement\n",
		"prompts/rules.md":                 "Built-in rules.\n",
		"scripts/checkout.sh":              "#!/bin/sh\necho built in\n",
		"skills/core/SKILL.md":             builtInSkill,
		"skills/core/playbooks/feature.md": "# Feature\n",
	} {
		files[path] = &fstest.MapFile{Data: []byte(body)}
	}
	return files
}

func over(t *testing.T, builtIn fs.FS, directory string) *Factory {
	t.Helper()
	loaded, err := LoadOver(builtIn, Folder{Path: directory})
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

func requireOrigins(t *testing.T, loaded *Factory, fromFolder ...string) {
	t.Helper()
	want := map[string]Origin{}
	for path := range loaded.Sources {
		want[path] = OriginProgram
	}
	for _, path := range fromFolder {
		want[path] = OriginFolder
	}
	if !maps.Equal(loaded.Origins, want) {
		t.Errorf("origins = %v, want %v", loaded.Origins, want)
	}
}

func TestAFolderWithNoFilesHasTheBuiltInFilesInEffect(t *testing.T) {
	for name, directory := range map[string]string{
		"empty":            t.TempDir(),
		"empty subfolders": emptyDirectories(t),
		"missing":          filepath.Join(t.TempDir(), "factory"),
	} {
		t.Run(name, func(t *testing.T) {
			loaded := over(t, builtInFiles(), directory)
			want := map[string]string{}
			for path, file := range builtInFiles() {
				want[path] = string(file.Data)
			}
			if !maps.Equal(loaded.Sources, want) {
				t.Errorf("sources = %v, want the built-in files", slices.Sorted(maps.Keys(loaded.Sources)))
			}
			requireOrigins(t, loaded)
		})
	}
}

func emptyDirectories(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"agents", "pipelines", "skills/core"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(name)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestTheProgramsOwnFilesLoadWithNoFolder(t *testing.T) {
	loaded, err := LoadFor(Folder{Path: filepath.Join(t.TempDir(), "factory")}, "default", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"pipelines/default.yaml", "agents/implement.md", "prompts/rules.md", "scripts/checkout.sh", "skills/core/SKILL.md"} {
		if body, err := fs.ReadFile(Shipped(), path); err != nil || loaded.Sources[path] != string(body) {
			t.Errorf("%s in effect is not the built-in one (%v)", path, err)
		}
	}
	requireOrigins(t, loaded)
}

func TestAFileOfTheFolderReplacesTheWholeBuiltInFile(t *testing.T) {
	for path, body := range map[string]string{
		"agents/implement.md":              "---\nharness: codex\n---\nOur way.\n",
		"pipelines/default.yaml":           "description: Ours.\nsteps:\n  - name: only\n    run: \"true\"\n",
		"prompts/rules.md":                 "Our rules.\n",
		"scripts/checkout.sh":              "#!/bin/sh\necho ours\n",
		"skills/core/SKILL.md":             "---\nname: core\ndescription: Our router.\n---\nOur way.\n",
		"skills/core/playbooks/feature.md": "",
	} {
		t.Run(path, func(t *testing.T) {
			loaded := over(t, builtInFiles(), writeFiles(t, map[string]string{path: body}))
			for other, file := range builtInFiles() {
				want := string(file.Data)
				if other == path {
					want = body
				}
				if got, found := loaded.Sources[other]; !found || got != want {
					t.Errorf("%s = %q, want %q", other, got, want)
				}
			}
			requireOrigins(t, loaded, path)
		})
	}
}

func TestAReplacedFileIsWhatARunGets(t *testing.T) {
	loaded := over(t, builtInFiles(), writeFiles(t, map[string]string{
		"agents/implement.md":    "---\nharness: codex\n---\nOur way.\n",
		"pipelines/default.yaml": "description: Ours.\nsteps:\n  - name: only\n    agent: implement\n",
		"prompts/rules.md":       "Our rules.\n",
	}))
	pipeline, _ := loaded.Pipeline("default")
	if pipeline.Description != "Ours." || len(pipeline.Steps) != 1 || pipeline.Steps[0].Name != "only" {
		t.Errorf("default = %+v, want only the steps of the folder's file", pipeline)
	}
	if got := loaded.Agents["implement"].Harness; got != "codex" {
		t.Errorf("the implement agent uses %q, want codex", got)
	}
	files := loaded.FilesFor("owner/repo")
	if files["prompts/rules.md"] != "Our rules.\n" || files["scripts/checkout.sh"] != "#!/bin/sh\necho built in\n" {
		t.Errorf("a run gets %v", files)
	}
}

func TestACopyOfABuiltInFileBelongsToTheFolder(t *testing.T) {
	directory := writeFiles(t, map[string]string{"agents/implement.md": builtInAgent})
	requireOrigins(t, over(t, builtInFiles(), directory), "agents/implement.md")

	next := builtInFiles()
	next["agents/implement.md"] = &fstest.MapFile{Data: []byte("---\nharness: claude\n---\nMake the change well.\n")}
	if got := over(t, next, directory).Sources["agents/implement.md"]; got != builtInAgent {
		t.Errorf("the update replaced the person's copy with %q", got)
	}
}

func TestAPipelineOfTheFolderExtendsTheBuiltInOne(t *testing.T) {
	directory := writeFiles(t, map[string]string{
		"pipelines/careful.yaml": "description: Ours.\nextends: default\nsteps:\n  - name: lint\n    after: checkout\n    run: make lint\n",
	})
	loaded := over(t, builtInFiles(), directory)
	requireOrigins(t, loaded, "pipelines/careful.yaml")
	if got := namesOfSteps(loaded, "careful"); !slices.Equal(got, []string{"checkout", "lint", "implement"}) {
		t.Errorf("careful has the steps %v", got)
	}
	if got := namesOfSteps(loaded, "default"); !slices.Equal(got, []string{"checkout", "implement"}) {
		t.Errorf("default has the steps %v, want the built-in ones", got)
	}

	next := builtInFiles()
	next["pipelines/default.yaml"] = &fstest.MapFile{Data: []byte("description: Built in.\nsteps:\n  - name: checkout\n    run: checkout.sh\n  - name: implement\n    agent: implement\n  - name: check\n    run: make check\n")}
	if got := namesOfSteps(over(t, next, directory), "careful"); !slices.Equal(got, []string{"checkout", "lint", "implement", "check"}) {
		t.Errorf("careful has the steps %v after the update, want the new built-in step too", got)
	}
}

func namesOfSteps(loaded *Factory, pipeline string) []string {
	var names []string
	for _, step := range loaded.Pipelines[pipeline].Steps {
		names = append(names, step.Name)
	}
	return names
}

func TestAReplacedPipelineCannotExtendTheOneItReplaces(t *testing.T) {
	_, err := LoadOver(builtInFiles(), Folder{Path: writeFiles(t, map[string]string{
		"pipelines/default.yaml": "description: Ours.\nextends: default\nsteps:\n  - name: checkout\n    run: ours.sh\n",
	})})
	if err == nil || !strings.Contains(err.Error(), "default: extends cycle: default -> default") {
		t.Fatalf("err = %v, want the cycle named", err)
	}
}

func TestAReplacedDefaultPipelineNeedsNoStepOfTheBuiltInOne(t *testing.T) {
	directory := writeFiles(t, map[string]string{
		"pipelines/default.yaml": "description: Ours.\nsteps:\n  - name: only\n    run: \"true\"\n",
	})
	if _, err := LoadFor(Folder{Path: directory}, "default", nil); err != nil {
		t.Fatalf("a person who replaces only the default pipeline cannot start: %v", err)
	}
}

func TestAnUpdateReachesAPersonWhoDidNotReplaceTheFile(t *testing.T) {
	directory := writeFiles(t, map[string]string{
		"prompts/rules.md":    "Our rules.\n",
		"prompts/house.md":    "Our house style.\n",
		"scripts/checkout.sh": "#!/bin/sh\necho ours\n",
	})
	before := over(t, builtInFiles(), directory)
	if before.Sources["agents/implement.md"] != builtInAgent {
		t.Fatalf("before the update, the implement agent = %q", before.Sources["agents/implement.md"])
	}

	const updated = "---\nharness: claude\n---\nMake the change, then test it.\n"
	next := builtInFiles()
	next["agents/implement.md"] = &fstest.MapFile{Data: []byte(updated)}
	next["prompts/rules.md"] = &fstest.MapFile{Data: []byte("New built-in rules.\n")}
	next["prompts/house.md"] = &fstest.MapFile{Data: []byte("A new built-in file with a name in use.\n")}
	next["prompts/new.md"] = &fstest.MapFile{Data: []byte("A new built-in file.\n")}
	delete(next, "agents/review.md")
	after := over(t, next, directory)
	for path, want := range map[string]string{
		"agents/implement.md": updated,
		"prompts/new.md":      "A new built-in file.\n",
		"prompts/rules.md":    "Our rules.\n",
		"prompts/house.md":    "Our house style.\n",
		"scripts/checkout.sh": "#!/bin/sh\necho ours\n",
	} {
		if got := after.Sources[path]; got != want {
			t.Errorf("after the update, %s = %q, want %q", path, got, want)
		}
	}
	if _, found := after.Sources["agents/review.md"]; found {
		t.Error("a built-in file that the update dropped is still in effect")
	}
	requireOrigins(t, after, "prompts/rules.md", "prompts/house.md", "scripts/checkout.sh")
}

func TestAWrongFileOfTheFolderIsNamedAndNotReplacedByTheBuiltInOne(t *testing.T) {
	for _, test := range []struct{ name, path, body, want string }{
		{"an agent", "agents/implement.md", "no front matter\n", "agents/implement.md: must start with ---"},
		{"a pipeline", "pipelines/default.yaml", "description: [not closed\n", "pipelines/default.yaml: "},
		{"a new pipeline that extends nothing", "pipelines/careful.yaml", "extends: gone\n", `careful: extends unknown pipeline "gone"`},
		{"a skill", "skills/core/SKILL.md", "---\nname: core\n---\n", "skill core: SKILL.md: "},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := writeFiles(t, map[string]string{test.path: test.body})
			if _, err := LoadOver(builtInFiles(), Folder{Path: directory}); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("err = %v, want it to say %q", err, test.want)
			}
			layers, err := ReadLayers(builtInFiles(), Folder{Path: directory})
			if err != nil || layers.Sources[test.path] != test.body || layers.Origins[test.path] != OriginFolder {
				t.Errorf("layers have %s = %q from %q (%v), want the wrong file from the folder", test.path, layers.Sources[test.path], layers.Origins[test.path], err)
			}
			if layers.Origins["prompts/rules.md"] != OriginProgram {
				t.Errorf("the origin of prompts/rules.md = %q, want the program", layers.Origins["prompts/rules.md"])
			}
		})
	}
}

func TestAPartOfTheFolderThatCannotBeReadIsAnErrorAndNeverTheBuiltInFiles(t *testing.T) {
	link := func(t *testing.T, target, path string) {
		t.Helper()
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	closed := func(t *testing.T, path string) {
		t.Helper()
		if os.Geteuid() == 0 {
			t.Skip("root reads every folder")
		}
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
	}
	ours := map[string]string{
		"agents/implement.md":  "---\nharness: codex\n---\nOur way.\n",
		"skills/core/SKILL.md": "---\nname: core\ndescription: Our router.\n---\nOur way.\n",
	}
	for _, test := range []struct {
		name, want string
		folder     func(t *testing.T) string
	}{
		{"the folder is closed", "factory", func(t *testing.T) string {
			directory := filepath.Join(t.TempDir(), "factory")
			if err := os.Rename(writeFiles(t, ours), directory); err != nil {
				t.Fatal(err)
			}
			closed(t, directory)
			return directory
		}},
		{"the folder is a file", "factory", func(t *testing.T) string {
			return filepath.Join(writeFiles(t, map[string]string{"factory": "x"}), "factory")
		}},
		{"the folder is a link to nothing", "factory", func(t *testing.T) string {
			directory := filepath.Join(t.TempDir(), "factory")
			link(t, filepath.Join(t.TempDir(), "gone"), directory)
			return directory
		}},
		{"a kind's folder is closed", "agents", func(t *testing.T) string {
			directory := writeFiles(t, ours)
			closed(t, filepath.Join(directory, "agents"))
			return directory
		}},
		{"a kind's folder is a file", "agents", func(t *testing.T) string {
			return writeFiles(t, map[string]string{"agents": "x"})
		}},
		{"a kind's folder is a link to nothing", "agents", func(t *testing.T) string {
			directory := t.TempDir()
			link(t, filepath.Join(t.TempDir(), "gone"), filepath.Join(directory, "agents"))
			return directory
		}},
		{"a file is closed", "agents/implement.md", func(t *testing.T) string {
			directory := writeFiles(t, ours)
			closed(t, filepath.Join(directory, "agents", "implement.md"))
			return directory
		}},
		{"a file is a link", "agents/implement.md", func(t *testing.T) string {
			directory := writeFiles(t, map[string]string{"agents/other.md": builtInAgent})
			link(t, filepath.Join(directory, "agents", "other.md"), filepath.Join(directory, "agents", "implement.md"))
			return directory
		}},
		{"a skill is closed", "skills/core", func(t *testing.T) string {
			directory := writeFiles(t, ours)
			closed(t, filepath.Join(directory, "skills", "core"))
			return directory
		}},
		{"a skill is a link to a folder", "skills/core", func(t *testing.T) string {
			directory := writeFiles(t, map[string]string{"skills/other/SKILL.md": "---\nname: other\ndescription: Another.\n---\n"})
			link(t, filepath.Join(writeFiles(t, ours), "skills", "core"), filepath.Join(directory, "skills", "core"))
			return directory
		}},
		{"the skills folder is a link to a folder", "skills", func(t *testing.T) string {
			directory := t.TempDir()
			link(t, filepath.Join(writeFiles(t, ours), "skills"), filepath.Join(directory, "skills"))
			return directory
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := test.folder(t)
			layers, err := ReadLayers(builtInFiles(), Folder{Path: directory})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("ReadLayers = %v, err = %v, want an error that names %s", layers.Origins, err, test.want)
			}
			if test.want == "factory" {
				if len(layers.Sources) != 0 || len(layers.Origins) != 0 {
					t.Errorf("ReadLayers = %v, want no file, because every file could be in the folder", layers.Origins)
				}
			} else {
				if layers.Origins["scripts/checkout.sh"] != OriginProgram || layers.Sources["scripts/checkout.sh"] == "" {
					t.Errorf("ReadLayers = %v, want the files that it could read", layers.Origins)
				}
				for path := range layers.Sources {
					if path == test.want || strings.HasPrefix(path, test.want+"/") {
						t.Errorf("ReadLayers has %s from the %s, which hides that the folder's cannot be read", path, layers.Origins[path])
					}
				}
			}
			if _, err := LoadOver(builtInFiles(), Folder{Path: directory}); err == nil || strings.Contains(err.Error(), "no pipelines") {
				t.Errorf("LoadOver err = %v, want why the folder cannot be read", err)
			}
		})
	}
}

func TestAFolderReachedThroughALinkLoads(t *testing.T) {
	linked := filepath.Join(t.TempDir(), "factory")
	if err := os.Symlink(writeFiles(t, map[string]string{"prompts/rules.md": "Our rules.\n"}), linked); err != nil {
		t.Fatal(err)
	}
	loaded := over(t, builtInFiles(), linked)
	if loaded.Sources["prompts/rules.md"] != "Our rules.\n" {
		t.Errorf("rules = %q", loaded.Sources["prompts/rules.md"])
	}
	requireOrigins(t, loaded, "prompts/rules.md")
}

func TestOnlyFactoryFilesOfTheProgramAreInEffect(t *testing.T) {
	builtIn := builtInFiles()
	for _, path := range []string{"manifest.yaml", "README.md", "skills/README.md", "scripts/lib/helper.sh"} {
		builtIn[path] = &fstest.MapFile{Data: []byte("Not a factory file.\n")}
	}
	loaded := over(t, builtIn, t.TempDir())
	if want := slices.Sorted(maps.Keys(builtInFiles())); !slices.Equal(slices.Sorted(maps.Keys(loaded.Sources)), want) {
		t.Errorf("sources = %v, want %v", slices.Sorted(maps.Keys(loaded.Sources)), want)
	}
}

func TestNothingReadsTheManifestThatAnOlderInitWrote(t *testing.T) {
	const name = "manifest.yaml"
	for what, put := range map[string]func(path string) error{
		"the hash of a file that the person deleted": func(path string) error {
			return os.WriteFile(path, []byte("files:\n    agents/implement.md: sha256:0123\n"), 0o600)
		},
		"text that is not YAML": func(path string) error { return os.WriteFile(path, []byte("[not closed\n"), 0o600) },
		"a link to nothing":     func(path string) error { return os.Symlink("gone", path) },
		"a folder":              func(path string) error { return os.Mkdir(path, 0o700) },
	} {
		t.Run(what, func(t *testing.T) {
			directory := writeFiles(t, map[string]string{"prompts/rules.md": "Our rules.\n"})
			if err := put(filepath.Join(directory, name)); err != nil {
				t.Fatal(err)
			}
			loaded := over(t, builtInFiles(), directory)
			if loaded.Sources["prompts/rules.md"] != "Our rules.\n" || loaded.Sources["agents/implement.md"] != builtInAgent {
				t.Errorf("rules = %q, implement = %q", loaded.Sources["prompts/rules.md"], loaded.Sources["agents/implement.md"])
			}
			requireOrigins(t, loaded, "prompts/rules.md")
		})
	}
}

func TestTheSizeCapCountsTheFilesInEffect(t *testing.T) {
	large := strings.Repeat("x", maxFileBytes)
	builtIn := builtInFiles()
	for _, name := range []string{"a", "b"} {
		builtIn["scripts/"+name+".sh"] = &fstest.MapFile{Data: []byte(large)}
	}
	if _, err := LoadOver(builtIn, Folder{Path: writeFiles(t, map[string]string{"scripts/c.sh": large, "scripts/d.sh": large})}); err == nil || !strings.Contains(err.Error(), "must add up to less than") {
		t.Errorf("err = %v, want the cap", err)
	}
	if _, err := LoadOver(builtIn, Folder{Path: writeFiles(t, map[string]string{"scripts/a.sh": large, "scripts/b.sh": large})}); err != nil {
		t.Errorf("two files that replace two built-in ones = %v, want them counted once", err)
	}
}
