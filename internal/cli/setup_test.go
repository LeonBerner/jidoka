package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/LeonBerner/tsune/internal/factory"
)

const (
	ourAgent    = "---\nharness: claude\n---\nOur own agent.\n"
	ourPipeline = "description: Ours.\nextends: default\nsteps:\n  - name: lint\n    after: checkout\n    run: make lint\n"
	theirAgent  = "---\nharness: codex\n---\nOur own review.\n"
	brokenAgent = "no front matter\n"
	allLoaded   = "factory loads: 1 pipeline, 6 agents, 0 automations\n"
)

func setup(t *testing.T, args ...string) (exitCode int, stdout, stderr string) {
	t.Helper()
	var out, problems bytes.Buffer
	exitCode = Execute(t.Context(), append([]string{"setup"}, args...), strings.NewReader(""), &out, &problems, "test")
	return exitCode, out.String(), problems.String()
}

func requireSetup(t *testing.T, args ...string) string {
	t.Helper()
	exitCode, stdout, stderr := setup(t, args...)
	if exitCode != 0 || stderr != "" {
		t.Fatalf("setup %q exits %d, stdout = %q, stderr = %q; want exit 0 and nothing on stderr", args, exitCode, stdout, stderr)
	}
	return stdout
}

func requireRefusal(t *testing.T, wantExit int, args []string, wants ...string) {
	t.Helper()
	exitCode, stdout, stderr := setup(t, args...)
	if exitCode != wantExit || stdout != "" {
		t.Errorf("setup %q exits %d, stdout = %q; want exit %d and nothing on stdout", args, exitCode, stdout, wantExit)
	}
	for _, want := range wants {
		if !strings.Contains(stderr, want) {
			t.Errorf("setup %q says %q, want %q in it", args, stderr, want)
		}
	}
}

func standInFolder(t *testing.T) string {
	t.Helper()
	folder := personFolder(t)
	t.Chdir(folder)
	return folder
}

func configured(t *testing.T) (directory, folder string) {
	t.Helper()
	directory = standInFolder(t)
	writeConfigFile(t, directory, "config.yaml", "server:\n  listen: 127.0.0.1:0\n  database: jobs.db\n\ngithub:\n  handle: tsune-bot\n")
	return directory, filepath.Join(directory, "factory")
}

func folderWith(t *testing.T, files map[string]string) string {
	t.Helper()
	directory, folder := configured(t)
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for path, body := range files {
		writeConfigFile(t, directory, "factory/"+path, body)
	}
	return folder
}

func builtIn(t *testing.T, path string) string {
	t.Helper()
	body, err := fs.ReadFile(factory.Shipped(), path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func builtInPaths(t *testing.T) []string {
	t.Helper()
	var paths []string
	if err := fs.WalkDir(factory.Shipped(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			paths = append(paths, path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return paths
}

func requireJSON(t *testing.T, got string, want any) {
	t.Helper()
	encoded, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var gotValue, wantValue any
	if err := json.Unmarshal([]byte(got), &gotValue); err != nil {
		t.Fatalf("stdout is not one JSON value: %v\n%s", err, got)
	}
	if err := json.Unmarshal(encoded, &wantValue); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Errorf("JSON = %s\nwant %s", got, encoded)
	}
}

type object map[string]any

func listing(t *testing.T, folderMarks map[string]string, footer, folder string) string {
	t.Helper()
	marks := map[string]string{}
	for _, path := range builtInPaths(t) {
		marks[path] = "program"
	}
	maps.Copy(marks, folderMarks)
	var text strings.Builder
	for _, path := range slices.Sorted(maps.Keys(marks)) {
		fmt.Fprintf(&text, "%-16s  %s\n", marks[path], path)
	}
	fmt.Fprintf(&text, "\n"+footer, len(marks), folder)
	return text.String()
}

func TestSetupShowNamesTheOriginOfEachFileInEffect(t *testing.T) {
	for _, test := range []struct {
		name   string
		folder func(t *testing.T) string
		marks  map[string]string
		footer string
	}{
		{"no folder", func(t *testing.T) string {
			_, folder := configured(t)
			return folder
		}, nil, "%d files in effect. The folder %s does not exist.\n"},
		{"an empty folder", func(t *testing.T) string {
			return folderWith(t, nil)
		}, nil, "%d files in effect. The folder is %s.\n"},
		{"changed, equal and new files", func(t *testing.T) string {
			return folderWith(t, map[string]string{
				"agents/implement.md":                    ourAgent,
				"agents/security.md":                     ourAgent,
				"prompts/rules.md":                       builtIn(t, "prompts/rules.md"),
				"projects/acme/widgets/prompts/rules.md": "Rules of one project.\n",
			})
		}, map[string]string{
			"agents/implement.md":                    "folder (changed)",
			"agents/security.md":                     "folder (new)",
			"projects/acme/widgets/prompts/rules.md": "folder (new)",
			"prompts/rules.md":                       "folder (equal)",
		}, "%d files in effect. The folder is %s.\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			folder := test.folder(t)
			want := listing(t, test.marks, test.footer, folder)
			if got := requireSetup(t, "show"); got != want {
				t.Errorf("setup show prints\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func TestSetupShowFitsIn80Columns(t *testing.T) {
	files := map[string]string{}
	for _, path := range builtInPaths(t) {
		files[path] = builtIn(t, path) + "\n"
	}
	folderWith(t, files)
	listing, _, _ := strings.Cut(requireSetup(t, "show"), "\n\n")
	for line := range strings.Lines(listing) {
		if width := utf8.RuneCountInString(strings.TrimSuffix(line, "\n")); width > 80 {
			t.Errorf("%d columns: %s", width, line)
		}
	}
}

func TestSetupShowPrintsAFileAsItIsInEffect(t *testing.T) {
	const raw = "#!/bin/sh\r\nprintf '\x1b[1m\x9b'"
	folderWith(t, map[string]string{
		"agents/implement.md": ourAgent,
		"prompts/empty.md":    "",
		"scripts/raw.sh":      raw,
	})
	for path, want := range map[string]string{
		"agents/implement.md": ourAgent,
		"prompts/empty.md":    "",
		"prompts/rules.md":    builtIn(t, "prompts/rules.md"),
		"scripts/raw.sh":      raw,
	} {
		if got := requireSetup(t, "show", path); got != want {
			t.Errorf("setup show %s prints %q, want %q", path, got, want)
		}
	}
}

func TestSetupShowAndDiffRefuseANameThatIsNotInEffect(t *testing.T) {
	folderWith(t, map[string]string{"agents/security.md": ourAgent})
	for _, name := range []string{
		"agents/gone.md", "agents", "pipelines/default.yml", "",
		"../config.yaml", "agents/../agents/implement.md", "factory/agents/implement.md",
	} {
		for _, command := range []string{"show", "diff"} {
			requireRefusal(t, 2, []string{command, name}, name, "tsune setup show")
			requireRefusal(t, 2, []string{command, name, "--json"}, name, "tsune setup show")
		}
	}
}

func TestSetupShowAsJSON(t *testing.T) {
	folder := folderWith(t, map[string]string{
		"agents/implement.md": ourAgent,
		"agents/security.md":  ourAgent,
		"prompts/rules.md":    builtIn(t, "prompts/rules.md"),
	})
	files := map[string]object{}
	for _, path := range builtInPaths(t) {
		files[path] = object{"path": path, "origin": "program"}
	}
	files["agents/implement.md"] = object{"path": "agents/implement.md", "origin": "folder", "change": "changed"}
	files["agents/security.md"] = object{"path": "agents/security.md", "origin": "folder", "change": "new"}
	files["prompts/rules.md"] = object{"path": "prompts/rules.md", "origin": "folder", "change": "equal"}
	var all []object
	for _, path := range slices.Sorted(maps.Keys(files)) {
		all = append(all, files[path])
	}
	requireJSON(t, requireSetup(t, "show", "--json"), object{"folder": folder, "problems": []string{}, "files": all})

	for path, body := range map[string]string{
		"agents/security.md": ourAgent,
		"scripts/check.sh":   builtIn(t, "scripts/check.sh"),
	} {
		file := files[path]
		file["content"] = body
		requireJSON(t, requireSetup(t, "show", path, "--json"), object{"folder": folder, "problems": []string{}, "files": []object{file}})
	}
}

func diffOf(t *testing.T, path, ours string) string {
	t.Helper()
	return factory.UnifiedDiff("program/"+path, "folder/"+path, builtIn(t, path), ours)
}

func TestSetupDiffShowsHowTheFolderDiffersFromTheProgram(t *testing.T) {
	folderWith(t, map[string]string{
		"agents/implement.md":    ourAgent,
		"agents/review.md":       theirAgent,
		"agents/security.md":     ourAgent,
		"pipelines/careful.yaml": ourPipeline,
		"prompts/rules.md":       builtIn(t, "prompts/rules.md"),
		"scripts/check.sh":       builtIn(t, "scripts/check.sh"),
	})
	want := diffOf(t, "agents/implement.md", ourAgent) + diffOf(t, "agents/review.md", theirAgent) + `
New files, with no built-in file:
  agents/security.md
  pipelines/careful.yaml

Equal to the built-in files. Delete these copies to get updates:
  prompts/rules.md
  scripts/check.sh
`
	got := requireSetup(t, "diff")
	if got != want {
		t.Errorf("setup diff prints\n%s\nwant\n%s", got, want)
	}
	if !strings.Contains(got, "\n+Our own agent.\n") {
		t.Errorf("the text of the person is not on a + line:\n%s", got)
	}
}

func TestSetupDiffWithOneKindOfChangeStartsWithIt(t *testing.T) {
	for _, test := range []struct{ name, path, body, want string }{
		{"a new file", "agents/security.md", ourAgent, "New files, with no built-in file:\n  agents/security.md\n"},
		{"an equal copy", "prompts/rules.md", builtIn(t, "prompts/rules.md"), "Equal to the built-in files. Delete these copies to get updates:\n  prompts/rules.md\n"},
		{"a changed file", "prompts/rules.md", "Our rules.\n", diffOf(t, "prompts/rules.md", "Our rules.\n")},
	} {
		t.Run(test.name, func(t *testing.T) {
			folderWith(t, map[string]string{test.path: test.body})
			if got := requireSetup(t, "diff"); got != test.want {
				t.Errorf("setup diff prints %q, want %q", got, test.want)
			}
		})
	}
}

func TestSetupDiffSaysThatTheFolderChangesNothing(t *testing.T) {
	const want = "Each file in effect comes from the program.\n"
	configured(t)
	if got := requireSetup(t, "diff"); got != want {
		t.Errorf("with no folder, setup diff prints %q, want %q", got, want)
	}
	folderWith(t, nil)
	if got := requireSetup(t, "diff"); got != want {
		t.Errorf("with an empty folder, setup diff prints %q, want %q", got, want)
	}
}

func TestSetupDiffOfOneFile(t *testing.T) {
	folder := folderWith(t, map[string]string{
		"agents/implement.md": ourAgent,
		"agents/security.md":  ourAgent,
		"prompts/rules.md":    builtIn(t, "prompts/rules.md"),
	})
	for _, test := range []struct {
		path, text string
		files      []object
	}{
		{
			"agents/implement.md", diffOf(t, "agents/implement.md", ourAgent),
			[]object{{"path": "agents/implement.md", "origin": "folder", "change": "changed", "diff": diffOf(t, "agents/implement.md", ourAgent)}},
		},
		{
			"agents/security.md", "agents/security.md is a new file, with no built-in file.\n",
			[]object{{"path": "agents/security.md", "origin": "folder", "change": "new"}},
		},
		{
			"prompts/rules.md", "prompts/rules.md is equal to the built-in file. Delete it to get updates.\n",
			[]object{{"path": "prompts/rules.md", "origin": "folder", "change": "equal"}},
		},
		{
			"agents/review.md", "agents/review.md comes from the program.\n",
			[]object{{"path": "agents/review.md", "origin": "program"}},
		},
	} {
		if got := requireSetup(t, "diff", test.path); got != test.text {
			t.Errorf("setup diff %s prints %q, want %q", test.path, got, test.text)
		}
		requireJSON(t, requireSetup(t, "diff", test.path, "--json"), object{"folder": folder, "problems": []string{}, "files": test.files})
	}
	requireJSON(t, requireSetup(t, "diff", "--json"), object{"folder": folder, "problems": []string{}, "files": []object{
		{"path": "agents/implement.md", "origin": "folder", "change": "changed", "diff": diffOf(t, "agents/implement.md", ourAgent)},
		{"path": "agents/security.md", "origin": "folder", "change": "new"},
		{"path": "prompts/rules.md", "origin": "folder", "change": "equal"},
	}})
}

func TestSetupNeverShowsABuiltInFileForOneThatItCannotRead(t *testing.T) {
	folder := folderWith(t, map[string]string{"agents/security.md": ourAgent})
	if err := os.Symlink("security.md", filepath.Join(folder, "agents", "implement.md")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"show"}, {"show", "agents/implement.md"}, {"diff"}, {"diff", "agents/implement.md"}, {"check"}} {
		exitCode, stdout, stderr := setup(t, args...)
		if exitCode != 1 || !strings.Contains(stderr, "agents/implement.md") || !strings.Contains(stderr, "must be a regular file") {
			t.Errorf("setup %q exits %d, stderr = %q; want exit 1 and the file that it cannot read", args, exitCode, stderr)
		}
		if strings.Contains(stdout, "program           agents/implement.md\n") || strings.Contains(stdout, builtIn(t, "agents/implement.md")) || strings.Contains(stdout, "comes from the program") {
			t.Errorf("setup %q takes the built-in file for one that it cannot read:\n%s", args, stdout)
		}
	}
}

func TestSetupShowAndDiffPrintWhatTheyCanBesideAFileThatNothingReads(t *testing.T) {
	folder := folderWith(t, map[string]string{"agents/implement.md": ourAgent, "pipelines/default.yml": ourPipeline})
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"show"}, "folder (changed)  agents/implement.md\n"},
		{[]string{"show"}, "program           pipelines/default.yaml\n"},
		{[]string{"diff"}, diffOf(t, "agents/implement.md", ourAgent)},
	} {
		exitCode, stdout, stderr := setup(t, test.args...)
		if exitCode != 1 || !strings.Contains(stdout, test.want) || !strings.Contains(stderr, "pipelines/default.yml") {
			t.Errorf("setup %q exits %d, stderr = %q; want exit 1, the unread file named, and stdout with\n%s", test.args, exitCode, stderr, test.want)
		}
		if strings.Contains(stdout, "pipelines/default.yml") {
			t.Errorf("setup %q takes the unread file for one in effect:\n%s", test.args, stdout)
		}
	}
	exitCode, stdout, _ := setup(t, "diff", "--json")
	if exitCode != 1 {
		t.Errorf("setup diff --json exits %d, want 1", exitCode)
	}
	requireJSON(t, stdout, object{"folder": folder, "problems": []string{
		"pipelines/default.yml: nothing reads this name: a file in pipelines/ is pipelines/<name>.yaml",
	}, "files": []object{
		{"path": "agents/implement.md", "origin": "folder", "change": "changed", "diff": diffOf(t, "agents/implement.md", ourAgent)},
	}})
}

func requireLoads(t *testing.T, want string, args ...string) {
	t.Helper()
	if got := requireSetup(t, append([]string{"check"}, args...)...); !strings.HasPrefix(got, want) {
		t.Errorf("setup check prints %q, want it to start with %q", got, want)
	}
}

func TestSetupCheckHasNoWarningForAFolderWithNothingToFix(t *testing.T) {
	configured(t)
	requireLoads(t, allLoaded)
	folderWith(t, nil)
	requireLoads(t, allLoaded)
	folderWith(t, map[string]string{
		"agents/implement.md":    ourAgent,
		"agents/security.md":     ourAgent,
		"pipelines/careful.yaml": ourPipeline,
	})
	requireLoads(t, "factory loads: 2 pipelines, 7 agents, 0 automations\n")
}

func TestSetupCheckWarnsAboutEqualCopies(t *testing.T) {
	folder := folderWith(t, map[string]string{
		"agents/implement.md": ourAgent,
		"prompts/rules.md":    builtIn(t, "prompts/rules.md"),
		"scripts/check.sh":    builtIn(t, "scripts/check.sh"),
	})
	const want = "tsune: warning: these files equal the built-in ones. Delete them to get updates:\n  prompts/rules.md\n  scripts/check.sh\n"
	exitCode, stdout, stderr := setup(t, "check")
	if exitCode != 0 || !strings.HasPrefix(stdout, allLoaded) || stderr != want {
		t.Errorf("setup check exits %d, stdout = %q, stderr = %q; want exit 0, %q and %q", exitCode, stdout, stderr, allLoaded, want)
	}
	requireJSON(t, requireSetup(t, "check", "--json"), object{"folder": folder, "problems": []string{}, "warnings": []object{
		{"path": "prompts/rules.md", "reason": "equal"},
		{"path": "scripts/check.sh", "reason": "equal"},
	}})
}

func TestSetupCheckChecksTheFolderAgainstTheConfig(t *testing.T) {
	directory, folder := configured(t)
	writeConfigFile(t, directory, "config.yaml", "server:\n  default_pipeline: ghost\n\ngithub:\n  handle: tsune-bot\n")
	const problem = `default_pipeline "ghost" is not in the factory`
	requireRefusal(t, 1, []string{"check"}, "tsune: the factory does not load:\n"+problem+"\n")
	exitCode, stdout, _ := setup(t, "check", "--json")
	if exitCode != 1 {
		t.Errorf("setup check --json exits %d, want 1", exitCode)
	}
	requireJSON(t, stdout, object{"folder": folder, "problems": []string{problem}, "warnings": []object{}})
}

func TestSetupCheckNamesEveryBadFileOnALineOfItsOwn(t *testing.T) {
	folder := folderWith(t, map[string]string{
		"agents/publish.md": brokenAgent,
		"agents/review.md":  "---\nharness: claude\ncolour: red\nsize: big\n---\nReview.\n",
	})
	requireRefusal(t, 1, []string{"check"}, "\nagents/publish.md: must start with ---", "\nagents/review.md: front matter", "colour", "size")
	if _, _, stderr := setup(t, "check"); strings.Contains(stderr, folder) {
		t.Errorf("stderr names the path of the folder on this machine: %q", stderr)
	}

	_, stdout, _ := setup(t, "check", "--json")
	var answer struct{ Problems []string }
	if err := json.Unmarshal([]byte(stdout), &answer); err != nil {
		t.Fatalf("%v: %q", err, stdout)
	}
	if len(answer.Problems) != 2 || !strings.HasPrefix(answer.Problems[0], "agents/publish.md: ") || !strings.HasPrefix(answer.Problems[1], "agents/review.md: ") {
		t.Errorf("problems = %q, want one for each file", answer.Problems)
	}
}

func TestSetupReadsAnotherFolderWithDir(t *testing.T) {
	folderWith(t, map[string]string{"agents/security.md": ourAgent})
	writeConfigFile(t, ".", "candidate/agents/review.md", brokenAgent)
	requireLoads(t, "factory loads: 1 pipeline, 7 agents, 0 automations\n")
	requireRefusal(t, 1, []string{"check", "--dir", "candidate"}, "\nagents/review.md: must start with ---")
	if _, got, _ := setup(t, "show", "--dir", "candidate"); !strings.Contains(got, "folder (changed)  agents/review.md\n") || strings.Contains(got, "agents/security.md") {
		t.Errorf("setup show --dir candidate prints\n%s", got)
	}
	if _, got, _ := setup(t, "diff", "--dir", "candidate"); got != diffOf(t, "agents/review.md", brokenAgent) {
		t.Errorf("setup diff --dir candidate prints\n%s", got)
	}
	requireSetup(t, "eject", "prompts/rules.md", "--dir", "candidate")
	if _, err := os.Stat("candidate/prompts/rules.md"); err != nil {
		t.Error(err)
	}
}

func TestSetupEjectCopiesABuiltInFileIntoTheFolder(t *testing.T) {
	for _, test := range []struct {
		name, path string
		mode       fs.FileMode
		folder     func(t *testing.T) string
	}{
		{"a prompt, with no folder", "prompts/rules.md", 0o600, func(t *testing.T) string {
			_, folder := configured(t)
			return folder
		}},
		{"a script, with an empty folder", "scripts/check.sh", 0o700, func(t *testing.T) string {
			return folderWith(t, nil)
		}},
		{"a file of a skill, beside a wrong file", "skills/core/playbooks/feature.md", 0o600, func(t *testing.T) string {
			return folderWith(t, map[string]string{"agents/review.md": brokenAgent})
		}},
		{"an agent, through a folder that is a link", "agents/review.md", 0o600, func(t *testing.T) string {
			_, folder := configured(t)
			shared := filepath.Join(t.TempDir(), "shared")
			if err := os.Mkdir(shared, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(shared, folder); err != nil {
				t.Fatal(err)
			}
			return folder
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			folder := test.folder(t)
			target := filepath.Join(folder, filepath.FromSlash(test.path))
			got := requireSetup(t, "eject", test.path)
			if want := "created " + target + "\nIt replaces the built-in file, and gets no updates from Tsune.\n"; got != want {
				t.Errorf("setup eject prints %q, want %q", got, want)
			}
			if body, err := os.ReadFile(target); err != nil || string(body) != builtIn(t, test.path) {
				t.Errorf("the copy = %q (%v), want the built-in file", body, err)
			}
			if info, err := os.Lstat(target); err != nil {
				t.Error(err)
			} else if info.Mode() != test.mode {
				t.Errorf("mode = %v, want %v", info.Mode(), test.mode)
			}
			for parent := filepath.Dir(target); parent != filepath.Dir(folder); parent = filepath.Dir(parent) {
				if info, err := os.Stat(parent); err != nil {
					t.Error(err)
				} else if info.Mode().Perm() != 0o700 {
					t.Errorf("%s has the mode %v, want 700", parent, info.Mode())
				}
			}
			if _, listed, _ := setup(t, "show"); !strings.Contains(listed, "folder (equal)    "+test.path+"\n") {
				t.Error("setup show does not name the folder as the origin of the copy")
			}
		})
	}
}

func TestSetupEjectNeverReplacesAFile(t *testing.T) {
	folder := folderWith(t, map[string]string{"prompts/rules.md": "Our rules.\n", "scripts/check.sh": builtIn(t, "scripts/check.sh")})
	for path, body := range map[string]string{"prompts/rules.md": "Our rules.\n", "scripts/check.sh": builtIn(t, "scripts/check.sh")} {
		requireRefusal(t, 2, []string{"eject", path}, path, "already exists", "tsune setup diff "+path)
		if got, err := os.ReadFile(filepath.Join(folder, path)); err != nil || string(got) != body {
			t.Errorf("%s = %q (%v) after a refused eject", path, got, err)
		}
	}
}

func TestSetupEjectRefusesANameWithNoBuiltInFileAndMakesNothing(t *testing.T) {
	directory, _ := configured(t)
	for _, name := range []string{
		"", ".", "agents", "agents/gone.md", "pipelines/default.yml", "factory/prompts/rules.md",
		"../config.yaml", "prompts/../prompts/rules.md", "./prompts/rules.md", "../factory/prompts/rules.md",
		filepath.Join(directory, "factory", "prompts", "rules.md"),
	} {
		requireRefusal(t, 2, []string{"eject", name}, "no built-in file", name, "tsune setup show")
	}
	if files := regularFiles(t, directory); !slices.Equal(files, []string{"config.yaml"}) {
		t.Errorf("a refused eject left %q", files)
	}
	if _, err := os.Lstat("factory"); err == nil {
		t.Error("a refused eject made the folder")
	}
}

func TestSetupEjectNeverWritesThroughALink(t *testing.T) {
	for _, test := range []struct{ name, link, target string }{
		{"the file is a link to a file", "prompts/rules.md", "mine.md"},
		{"the file is a link to nothing", "prompts/rules.md", "gone.md"},
		{"its folder is a link out of the factory", "prompts", ""},
		{"its folder is a link to a folder in the factory", "prompts", "factory/agents"},
	} {
		t.Run(test.name, func(t *testing.T) {
			folder := folderWith(t, map[string]string{"agents/security.md": ourAgent})
			directory := filepath.Dir(folder)
			outside := t.TempDir()
			target := outside
			if test.target != "" {
				target = filepath.Join(directory, test.target)
			}
			writeConfigFile(t, directory, "mine.md", "Mine.\n")
			link := filepath.Join(folder, filepath.FromSlash(test.link))
			if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			before := regularFiles(t, directory)
			requireRefusal(t, 2, []string{"eject", "prompts/rules.md"}, test.link)
			if after := regularFiles(t, directory); !slices.Equal(after, before) {
				t.Errorf("a refused eject changed the files from %q to %q", before, after)
			}
			if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
				t.Errorf("eject wrote %v out of the folder (%v)", entries, err)
			}
			if body, _ := os.ReadFile(filepath.Join(directory, "mine.md")); string(body) != "Mine.\n" {
				t.Errorf("eject wrote %q through the link", body)
			}
			if info, err := os.Lstat(link); err != nil || info.Mode()&fs.ModeSymlink == 0 {
				t.Errorf("eject replaced the link (%v)", err)
			}
		})
	}
}

func TestSetupRefusesAFolderThatIsNamedAndMissing(t *testing.T) {
	directory, _ := configured(t)
	commands := [][]string{{"show"}, {"diff"}, {"check"}, {"eject", "prompts/rules.md"}}
	for _, args := range commands {
		requireRefusal(t, 2, append(args, "--dir", "misspelled"), "misspelled does not exist")
	}
	writeConfigFile(t, directory, "config.yaml", "server:\n  factory: misspelled\n\ngithub:\n  handle: tsune-bot\n")
	for _, args := range commands {
		requireRefusal(t, 2, args, "misspelled does not exist")
	}
	if _, err := os.Lstat("misspelled"); err == nil {
		t.Error("eject made a folder with a misspelled name, which hides the files of the person")
	}
}

func TestAnUnknownSetupCommandIsRefusedAndTheFactoryCommandIsGone(t *testing.T) {
	configured(t)
	for _, test := range []struct {
		args    []string
		unknown string
	}{
		{[]string{"setup", "chekc"}, "chekc"},
		{[]string{"factory"}, "factory"},
		{[]string{"factory", "check"}, "factory"},
		{[]string{"factory", "upgrade"}, "factory"},
	} {
		var stdout, stderr bytes.Buffer
		exitCode := Execute(t.Context(), test.args, strings.NewReader(""), &stdout, &stderr, "test")
		if exitCode != 2 || !strings.Contains(stderr.String(), fmt.Sprintf("unknown command %q", test.unknown)) {
			t.Errorf("tsune %q exits %d, stderr = %q; want exit 2 and the unknown command %q, because a CI job takes exit 0 for a check that passed", test.args, exitCode, stderr.String(), test.unknown)
		}
	}
}

func openTerminalAt(t *testing.T, path string) *os.File {
	t.Helper()
	terminal, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = terminal.Close() })
	return terminal
}

func setupOnTerminal(t *testing.T, args ...string) (exitCode int, seen string) {
	t.Helper()
	screen, terminal := openTerminal(t)
	read := make(chan string)
	go func() {
		// Linux ends the read with EIO when the other side closes.
		body, _ := io.ReadAll(screen)
		read <- string(body)
	}()
	exitCode = Execute(t.Context(), append([]string{"setup"}, args...), strings.NewReader(""), terminal, terminal, "test")
	if err := terminal.Close(); err != nil {
		t.Fatal(err)
	}
	return exitCode, strings.ReplaceAll(<-read, "\r\n", "\n")
}

func requireNoControls(t *testing.T, text string) {
	t.Helper()
	for _, r := range text {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError) {
			t.Fatalf("the output has %q: %q", r, text)
		}
	}
}

func TestSetupShowsControlCharactersOnATerminalAsText(t *testing.T) {
	const (
		hostile = "Our rules.\r\n\tBe \x1b[2Jkind,\u202e or \u009b1m\x9b not. Größe 日本\n"
		visible = `Our rules.\r` + "\n\tBe " + `\x1b[2Jkind,\u202e or \u009b1m\x9b not. Größe 日本` + "\n"
	)
	folderWith(t, map[string]string{"prompts/house.md": hostile, "prompts/rules.md": hostile})
	exitCode, seen := setupOnTerminal(t, "show", "prompts/house.md")
	if exitCode != 0 || seen != visible {
		t.Errorf("setup show exits %d and a terminal gets %q, want %q", exitCode, seen, visible)
	}
	for _, args := range [][]string{{"diff"}, {"diff", "prompts/rules.md"}} {
		exitCode, seen = setupOnTerminal(t, args...)
		if exitCode != 0 || !strings.Contains(seen, `+Our rules.\r`+"\n") || !strings.Contains(seen, `\x1b[2Jkind`) {
			t.Errorf("setup %q exits %d and a terminal gets %q", args, exitCode, seen)
		}
		requireNoControls(t, seen)
	}

	saved, err := os.Create("saved.patch")
	if err != nil {
		t.Fatal(err)
	}
	exitCode = Execute(t.Context(), []string{"setup", "diff", "prompts/rules.md"}, strings.NewReader(""), saved, io.Discard, "test")
	if err := saved.Close(); err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile("saved.patch"); err != nil || exitCode != 0 || string(body) != diffOf(t, "prompts/rules.md", hostile) {
		t.Errorf("setup diff exits %d and a file gets %q (%v), want the diff as it is, for patch", exitCode, body, err)
	}
}

func TestSetupCheckNeverPrintsControlCharactersOfTheFolder(t *testing.T) {
	for _, test := range []struct{ name, path, body, want string }{
		{"in the name of a file", "pipelines/a\x1b[2Jb.yml", ourPipeline, `a\x1b[2Jb.yml`},
		{"in the text of a file", "agents/review.md", "---\nharness: claude\n\"\\e[2Jcolour\": red\n---\nReview.\n", `\x1b[2Jcolour`},
	} {
		t.Run(test.name, func(t *testing.T) {
			folderWith(t, map[string]string{test.path: test.body})
			requireRefusal(t, 1, []string{"check"}, test.want)
			_, _, stderr := setup(t, "check")
			requireNoControls(t, stderr)
		})
	}
}
