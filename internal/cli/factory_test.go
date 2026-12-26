package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/fakegh"
)

func initIn(t *testing.T) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if exitCode := Execute(t.Context(), []string{"init"}, strings.NewReader(""), &stdout, &stderr, "test"); exitCode != 0 {
		t.Fatalf("init exits %d, stderr = %q", exitCode, stderr.String())
	}
	return stdout.String()
}

func TestInitCopiesNoFactoryFile(t *testing.T) {
	directory := inTempDirectory(t)
	stdout := initIn(t)
	if _, err := os.Lstat(filepath.Join(directory, "factory")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("init made a factory folder (%v), and each copy in it would get no update", err)
	}
	if strings.Contains(stdout, "factory/") {
		t.Errorf("init names a folder that it did not make, so a git add of it would fail:\n%s", stdout)
	}
}

func TestInitLeavesTheFactoryFolderOfAPersonAlone(t *testing.T) {
	directory := inTempDirectory(t)
	want := map[string]string{
		"manifest.yaml":       "files:\n    prompts/rules.md: sha256:0123\n",
		"pipelines/ours.yaml": ourPipeline,
		"prompts/rules.md":    "Our rules.\n",
	}
	for path, body := range want {
		writeConfigFile(t, directory, "factory/"+path, body)
	}
	stdout := initIn(t)
	folder := filepath.Join(directory, "factory")
	got := map[string]string{}
	for _, path := range regularFiles(t, folder) {
		body, err := os.ReadFile(filepath.Join(folder, filepath.FromSlash(path)))
		if err != nil {
			t.Fatal(err)
		}
		got[path] = string(body)
	}
	if !maps.Equal(got, want) {
		t.Errorf("the folder has %q after init, want only the files of the person as they were", slices.Sorted(maps.Keys(got)))
	}
	if strings.Contains(stdout, "factory/prompts") {
		t.Errorf("init says that it did something with a file of the folder:\n%s", stdout)
	}
}

func nextVersion(t *testing.T) fstest.MapFS {
	t.Helper()
	next := fstest.MapFS{}
	for _, path := range builtInPaths(t) {
		next[path] = &fstest.MapFile{Data: []byte(builtIn(t, path) + "\n# Changed in the next version.\n")}
	}
	return next
}

func TestTheNextVersionReachesAPersonWhoRanInitExceptInTheFilesThatTheyReplaced(t *testing.T) {
	const replaced = "agents/review.md"
	directory := inTempDirectory(t)
	initIn(t)
	writeConfigFile(t, directory, "factory/"+replaced, theirAgent)
	next := nextVersion(t)
	loaded, err := factory.LoadOver(next, factory.Folder{Path: filepath.Join(directory, "factory")})
	if err != nil {
		t.Fatal(err)
	}
	var stale []string
	for path, file := range next {
		if path != replaced && loaded.Sources[path] != string(file.Data) {
			stale = append(stale, path)
		}
	}
	if slices.Sort(stale); len(stale) != 0 {
		t.Errorf("%d of %d files stay at the old version, such as %s", len(stale), len(next), stale[0])
	}
	if loaded.Sources[replaced] != theirAgent {
		t.Errorf("the update changed %s, which the person replaced", replaced)
	}
}

func TestAnUneditedCopyOfAnOlderVersionCountsAsAChangeOfThePerson(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	const older = "The rules of an older version.\n"
	folder := folderWith(t, map[string]string{
		"prompts/rules.md": older,
		"manifest.yaml":    fmt.Sprintf("files:\n    prompts/rules.md: sha256:%x\n", sha256.Sum256([]byte(older))),
	})
	inEffect := "1 file from " + folder + ": replaces prompts/rules.md\n"
	if got := requireSetup(t, "check"); got != allLoaded+inEffect {
		t.Errorf("setup check prints %q, want %q", got, allLoaded+inEffect)
	}
	if got := requireSetup(t, "diff"); got != diffOf(t, "prompts/rules.md", older) {
		t.Errorf("setup diff prints\n%s", got)
	}
	log := runStartUntilListening(t, filepath.Join(filepath.Dir(folder), "config.yaml"))
	if !strings.Contains(log, "tsune: "+inEffect) {
		t.Errorf("the start log = %q, want %q", log, inEffect)
	}
	if strings.Contains(log, "out of date") || strings.Contains(log, "factory upgrade") {
		t.Errorf("the start warns about the copy, and names a command that is gone:\n%s", log)
	}
}

func TestStartAndCheckNeedNoFactoryFolder(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	directory := initFactory(t)
	writeConfigFile(t, directory, "config.yaml", "server:\n  listen: 127.0.0.1:0\n  database: state/jobs.db\n\ngithub:\n  handle: tsune-bot\n")
	if err := os.RemoveAll(filepath.Join(directory, "factory")); err != nil {
		t.Fatal(err)
	}
	requireStarts := func(when string) {
		t.Helper()
		if exitCode, stdout, stderr := setup(t, "check"); exitCode != 0 || !strings.HasPrefix(stdout, "factory loads: ") {
			t.Errorf("%s, setup check exits %d, stdout = %q, stderr = %q", when, exitCode, stdout, stderr)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		stderr := &cancelOnListen{cancel: cancel}
		if exitCode := Execute(ctx, []string{"start"}, strings.NewReader(""), &bytes.Buffer{}, stderr, "test"); exitCode != 0 || strings.Contains(stderr.body.String(), "factory file") {
			t.Errorf("%s, start exits %d, stderr = %q; want a start with no warning about factory files", when, exitCode, stderr.body.String())
		}
	}
	requireStarts("with no folder")
	writeConfigFile(t, directory, "factory/prompts/rules.md", "Our rules.\n")
	requireStarts("with one replaced prompt")
}

func TestAFactoryFolderThatTheConfigNamesMustExist(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	for _, name := range []string{"misspelled", "factory"} {
		t.Run(name, func(t *testing.T) {
			directory := inTempDirectory(t)
			writeConfigFile(t, directory, "config.yaml", "server:\n  listen: 127.0.0.1:0\n  database: state/jobs.db\n  factory: "+name+"\n\ngithub:\n  handle: tsune-bot\n")
			requireRefused := func(command string, exitCode int, stderr string) {
				t.Helper()
				if exitCode == 0 || !strings.Contains(stderr, name+" does not exist") || !strings.Contains(stderr, "remove server.factory") {
					t.Errorf("%s exits %d, stderr = %q; want it to say that the folder does not exist, and that the setting can go", command, exitCode, stderr)
				}
			}
			exitCode, _, checked := setup(t, "check")
			requireRefused("setup check", exitCode, checked)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			started := &cancelOnListen{cancel: cancel}
			exitCode = Execute(ctx, []string{"start"}, strings.NewReader(""), &bytes.Buffer{}, started, "test")
			requireRefused("start", exitCode, started.body.String())
		})
	}
}

func TestTheInstalledConfigNeedsNoFactoryFolder(t *testing.T) {
	directory := initFactory(t)
	if err := os.RemoveAll(filepath.Join(directory, "factory")); err != nil {
		t.Fatal(err)
	}
	if exitCode, stdout, stderr := setup(t, "check"); exitCode != 0 {
		t.Fatalf("exit = %d, stdout = %q, stderr = %q", exitCode, stdout, stderr)
	}
}

func TestStartAndCheckSayWhatComesFromTheFolder(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	directory := inTempDirectory(t)
	writeConfigFile(t, directory, "config.yaml", "server:\n  listen: 127.0.0.1:0\n  database: state/jobs.db\n\ngithub:\n  handle: tsune-bot\n")
	folder := filepath.Join(directory, "factory")
	requireLine := func(want string) {
		t.Helper()
		if exitCode, stdout, stderr := setup(t, "check"); exitCode != 0 || !strings.HasPrefix(stdout, "factory loads: ") || !strings.HasSuffix(stdout, " automations\n"+want+"\n") || stderr != "" {
			t.Errorf("setup check exits %d, stdout = %q, stderr = %q; want the counts and then %q", exitCode, stdout, stderr, want)
		}
		if log := runStartUntilListening(t, filepath.Join(directory, "config.yaml")); strings.Count(log, "tsune: "+want+"\n") != 1 {
			t.Errorf("the start log = %q, want the line %q", log, want)
		}
	}
	requireLine("only the built-in files are in effect: " + folder + " does not exist")
	writeConfigFile(t, directory, "factory/README.md", "# Ours\n")
	requireLine("only the built-in files are in effect: " + folder + " has no factory files")
	writeConfigFile(t, directory, "factory/prompts/rules.md", "Our rules.\n")
	requireLine("1 file from " + folder + ": replaces prompts/rules.md")
	writeConfigFile(t, directory, "factory/pipelines/ours.yaml", "description: Ours.\nextends: default\n")
	requireLine("2 files from " + folder + ": replaces prompts/rules.md; adds pipelines/ours.yaml")
	for _, name := range []string{"a", "b", "c"} {
		writeConfigFile(t, directory, "factory/prompts/"+name+".md", "More.\n")
	}
	requireLine("5 files from " + folder + ": replaces prompts/rules.md; adds pipelines/ours.yaml, prompts/a.md, prompts/b.md, prompts/c.md")
	writeConfigFile(t, directory, "factory/prompts/d.md", "More.\n")
	requireLine("6 files from " + folder + ": replaces 1, adds 5")
}

func TestAFactoryFolderNamedOnTheCommandLineMustExist(t *testing.T) {
	initFactory(t)
	for name, args := range map[string][]string{
		"setup check": {"setup", "check", "--dir", "misspelled"},
		"eval start":  {"eval", "start", "--dry-run", "--factory", "misspelled"},
	} {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if exitCode := Execute(t.Context(), args, strings.NewReader(""), &stdout, &stderr, "test"); exitCode == 0 || !strings.Contains(stderr.String(), "misspelled") || strings.Contains(stderr.String(), "server.factory") || strings.Contains(stderr.String(), "no pipelines") {
				t.Fatalf("exit = %d, stdout = %q, stderr = %q; want it to say that the folder does not exist", exitCode, stdout.String(), stderr.String())
			}
		})
	}
}

func initFactory(t *testing.T) string {
	t.Helper()
	directory := inTempDirectory(t)
	if exitCode := Execute(t.Context(), []string{"init"}, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}, "test"); exitCode != 0 {
		t.Fatalf("init exit code = %d", exitCode)
	}
	return directory
}

func TestStartNamesEveryFactoryProblemAndTheCheckCommand(t *testing.T) {
	directory := initFactory(t)
	writeConfigFile(t, directory, "factory/agents/review.md", "no front matter\n")
	writeConfigFile(t, directory, "factory/agents/publish.md", "no front matter\n")
	var stderr bytes.Buffer
	exitCode := Execute(t.Context(), []string{"start"}, strings.NewReader(""), &bytes.Buffer{}, &stderr, "test")
	for _, want := range []string{"\nagents/publish.md: ", "\nagents/review.md: ", "\nRun tsune setup check to check a fix without starting"} {
		if exitCode == 0 || !strings.Contains(stderr.String(), want) {
			t.Errorf("exit = %d, stderr = %q, want %q", exitCode, stderr.String(), want)
		}
	}
}
