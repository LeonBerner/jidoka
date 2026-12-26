package cli

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/fakegh"
)

func TestInitWritesFactoryManifestAndFactoryIsCurrent(t *testing.T) {
	directory := inTempDirectory(t)
	var stdout, stderr bytes.Buffer
	if exitCode := Execute(t.Context(), []string{"init"}, strings.NewReader(""), &stdout, &stderr, "test"); exitCode != 0 {
		t.Fatalf("exit code = %d, stderr = %q", exitCode, stderr.String())
	}
	factoryDir := filepath.Join(directory, "factory")
	info, err := os.Stat(filepath.Join(factoryDir, factory.ManifestName))
	if err != nil {
		t.Fatalf("manifest missing: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("manifest mode = %o, want 600", info.Mode().Perm())
	}
	updates, err := factory.Check(factoryDir)
	if err != nil || len(updates) != 0 {
		t.Fatalf("updates = %+v, err = %v", updates, err)
	}
	manifest, _, err := factory.LoadManifest(factoryDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"skills/core/SKILL.md", "skills/core/playbooks/bug-fix.md"} {
		want, err := fs.ReadFile(factory.Shipped(), path)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(filepath.Join(factoryDir, filepath.FromSlash(path))); !bytes.Equal(got, want) || manifest.Files[path] != factory.HashBytes(want) {
			t.Errorf("init wrote %s as %q, with %q in the manifest", path, got, manifest.Files[path])
		}
	}
}

func TestStartWarnsAboutOutdatedFactoryFilesAndNamesUpgradeCommand(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	directory := inTempDirectory(t)
	if exitCode := Execute(t.Context(), []string{"init"}, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}, "test"); exitCode != 0 {
		t.Fatalf("init exit code = %d", exitCode)
	}
	writeConfigFile(t, directory, "config.yaml", "server:\n  listen: 127.0.0.1:0\n  database: state/jobs.db\n  factory: factory\n\ngithub:\n  handle: tsune-bot\n")

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	freshStderr := &cancelOnListen{cancel: cancel}
	if exitCode := Execute(ctx, []string{"start"}, strings.NewReader(""), &bytes.Buffer{}, freshStderr, "test"); exitCode != 0 {
		t.Fatalf("fresh start exit = %d, stderr = %q", exitCode, freshStderr.body.String())
	}
	if strings.Contains(freshStderr.body.String(), "factory file") {
		t.Fatalf("unexpected factory warning on fresh install: %q", freshStderr.body.String())
	}

	factoryDir := filepath.Join(directory, "factory")
	manifest, _, err := factory.LoadManifest(factoryDir)
	if err != nil {
		t.Fatal(err)
	}
	oldScript := []byte("#!/bin/sh\necho old publish\n")
	if err := os.WriteFile(filepath.Join(factoryDir, "scripts", "publish.sh"), oldScript, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest.Files["scripts/publish.sh"] = factory.HashBytes(oldScript)

	if err := os.WriteFile(filepath.Join(factoryDir, "agents", "publish.md"), []byte("---\nharness: claude\n---\nTeam custom publish.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest.Files["agents/publish.md"] = factory.HashBytes([]byte("---\nharness: claude\n---\nOlder shipped publish.\n"))

	if err := os.Remove(filepath.Join(factoryDir, "scripts", "revise.sh")); err != nil {
		t.Fatal(err)
	}
	if err := factory.WriteManifest(factoryDir, manifest); err != nil {
		t.Fatal(err)
	}

	ctx2, cancel2 := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel2()
	staleStderr := &cancelOnListen{cancel: cancel2}
	if exitCode := Execute(ctx2, []string{"start"}, strings.NewReader(""), &bytes.Buffer{}, staleStderr, "test"); exitCode != 0 {
		t.Fatalf("stale start exit = %d, stderr = %q", exitCode, staleStderr.body.String())
	}
	output := staleStderr.body.String()
	for _, want := range []string{
		"tsune: warning:",
		"agents/publish.md (edited)",
		"scripts/publish.sh",
		"tsune factory upgrade",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("start stderr missing %q:\n%s", want, output)
		}
	}
	if strings.Contains(output, "scripts/revise.sh") {
		t.Fatalf("start warns about a file that now comes from the program:\n%s", output)
	}
}

func TestStartAndCheckNeedNoFactoryFolder(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	directory := initFactory(t)
	writeConfigFile(t, directory, "config.yaml", "server:\n  listen: 127.0.0.1:0\n  database: .tsune/jobs.db\n\ngithub:\n  handle: tsune-bot\n")
	if err := os.RemoveAll(filepath.Join(directory, "factory")); err != nil {
		t.Fatal(err)
	}
	requireStarts := func(when string) {
		t.Helper()
		if exitCode, stdout, stderr := factoryCheck(t); exitCode != 0 || !strings.HasPrefix(stdout, "factory loads: ") {
			t.Errorf("%s, factory check exits %d, stdout = %q, stderr = %q", when, exitCode, stdout, stderr)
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
			writeConfigFile(t, directory, "config.yaml", "server:\n  listen: 127.0.0.1:0\n  database: .tsune/jobs.db\n  factory: "+name+"\n\ngithub:\n  handle: tsune-bot\n")
			requireRefused := func(command string, exitCode int, stderr string) {
				t.Helper()
				if exitCode == 0 || !strings.Contains(stderr, name+" does not exist") || !strings.Contains(stderr, "remove server.factory") {
					t.Errorf("%s exits %d, stderr = %q; want it to say that the folder does not exist, and that the setting can go", command, exitCode, stderr)
				}
			}
			exitCode, _, checked := factoryCheck(t)
			requireRefused("factory check", exitCode, checked)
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
	if exitCode, stdout, stderr := factoryCheck(t); exitCode != 0 {
		t.Fatalf("exit = %d, stdout = %q, stderr = %q", exitCode, stdout, stderr)
	}
}

func TestStartAndCheckSayWhatComesFromTheFolder(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	directory := inTempDirectory(t)
	writeConfigFile(t, directory, "config.yaml", "server:\n  listen: 127.0.0.1:0\n  database: .tsune/jobs.db\n\ngithub:\n  handle: tsune-bot\n")
	folder := filepath.Join(directory, "factory")
	requireLine := func(want string) {
		t.Helper()
		if exitCode, stdout, stderr := factoryCheck(t); exitCode != 0 || !strings.HasPrefix(stdout, "factory loads: ") || !strings.HasSuffix(stdout, " automations\n"+want+"\n") || stderr != "" {
			t.Errorf("factory check exits %d, stdout = %q, stderr = %q; want the counts and then %q", exitCode, stdout, stderr, want)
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
		"factory check": {"factory", "check", "--dir", "misspelled"},
		"eval start":    {"eval", "start", "--dry-run", "--factory", "misspelled"},
	} {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if exitCode := Execute(t.Context(), args, strings.NewReader(""), &stdout, &stderr, "test"); exitCode == 0 || !strings.Contains(stderr.String(), "misspelled") || strings.Contains(stderr.String(), "server.factory") {
				t.Fatalf("exit = %d, stdout = %q, stderr = %q; want it to say that the folder does not exist", exitCode, stdout.String(), stderr.String())
			}
		})
	}
}

func TestFactoryUpgradeCLIHandlesUneditedEditedMissingAndForce(t *testing.T) {
	directory := inTempDirectory(t)
	if exitCode := Execute(t.Context(), []string{"init"}, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}, "test"); exitCode != 0 {
		t.Fatalf("init exit code = %d", exitCode)
	}

	factoryDir := filepath.Join(directory, "factory")
	manifest, _, err := factory.LoadManifest(factoryDir)
	if err != nil {
		t.Fatal(err)
	}
	oldScript := []byte("#!/bin/sh\necho old publish\n")
	if err := os.WriteFile(filepath.Join(factoryDir, "scripts", "publish.sh"), oldScript, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest.Files["scripts/publish.sh"] = factory.HashBytes(oldScript)

	editedPublish := "---\nharness: claude\n---\nTeam custom publish prompt.\n"
	if err := os.WriteFile(filepath.Join(factoryDir, "agents", "publish.md"), []byte(editedPublish), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest.Files["agents/publish.md"] = factory.HashBytes([]byte("---\nharness: claude\n---\nOlder shipped publish.\n"))

	customizedReview := "---\nharness: codex\n---\nTeam custom review prompt.\n"
	if err := os.WriteFile(filepath.Join(factoryDir, "agents", "review.md"), []byte(customizedReview), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(filepath.Join(factoryDir, "scripts", "revise.sh")); err != nil {
		t.Fatal(err)
	}
	if err := factory.WriteManifest(factoryDir, manifest); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if exitCode := Execute(t.Context(), []string{"factory", "upgrade"}, strings.NewReader(""), &stdout, &stderr, "test"); exitCode != 0 {
		t.Fatalf("upgrade exit = %d, stderr = %q", exitCode, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{
		"updated scripts/publish.sh",
		"created scripts/revise.sh",
		"skipped agents/publish.md",
		"--- agents/publish.md (installed)",
		"+++ agents/publish.md (shipped)",
		"-Team custom publish prompt.",
		"--force",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("upgrade output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "agents/review.md") {
		t.Fatalf("upgrade should not touch customized current file:\n%s", out)
	}

	wantPublishScript, _ := fs.ReadFile(factory.Shipped(), "scripts/publish.sh")
	wantReviseScript, _ := fs.ReadFile(factory.Shipped(), "scripts/revise.sh")
	wantPublishAgent, _ := fs.ReadFile(factory.Shipped(), "agents/publish.md")

	if got, _ := os.ReadFile(filepath.Join(factoryDir, "scripts", "publish.sh")); !bytes.Equal(got, wantPublishScript) {
		t.Fatalf("scripts/publish.sh was not updated")
	}
	if info, err := os.Stat(filepath.Join(factoryDir, "scripts", "publish.sh")); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("scripts/publish.sh mode = %v, err = %v", info, err)
	}
	if got, _ := os.ReadFile(filepath.Join(factoryDir, "scripts", "revise.sh")); !bytes.Equal(got, wantReviseScript) {
		t.Fatalf("scripts/revise.sh was not created")
	}
	if info, err := os.Stat(filepath.Join(factoryDir, "scripts", "revise.sh")); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("scripts/revise.sh mode = %v, err = %v", info, err)
	}
	if got, _ := os.ReadFile(filepath.Join(factoryDir, "agents", "publish.md")); string(got) != editedPublish {
		t.Fatalf("agents/publish.md was overwritten without --force: %q", got)
	}

	stdout.Reset()
	stderr.Reset()
	if exitCode := Execute(t.Context(), []string{"factory", "upgrade", "--force"}, strings.NewReader(""), &stdout, &stderr, "test"); exitCode != 0 {
		t.Fatalf("forced upgrade exit = %d, stderr = %q", exitCode, stderr.String())
	}
	if !strings.Contains(stdout.String(), "updated agents/publish.md") {
		t.Fatalf("forced upgrade output = %q", stdout.String())
	}
	if got, _ := os.ReadFile(filepath.Join(factoryDir, "agents", "publish.md")); !bytes.Equal(got, wantPublishAgent) {
		t.Fatalf("agents/publish.md was not overwritten with --force")
	}
	if got, _ := os.ReadFile(filepath.Join(factoryDir, "agents", "review.md")); string(got) != customizedReview {
		t.Fatalf("customized agents/review.md was overwritten by --force: %q", got)
	}

	stdout.Reset()
	stderr.Reset()
	if exitCode := Execute(t.Context(), []string{"factory", "upgrade"}, strings.NewReader(""), &stdout, &stderr, "test"); exitCode != 0 {
		t.Fatalf("third upgrade exit = %d, stderr = %q", exitCode, stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != "factory is up to date" {
		t.Fatalf("third upgrade output = %q", stdout.String())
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

func factoryCheck(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	exitCode := Execute(t.Context(), append([]string{"factory", "check"}, args...), strings.NewReader(""), &stdout, &stderr, "test")
	return exitCode, stdout.String(), stderr.String()
}

func TestFactoryCheckPassesTheStarterFactoryAndCountsIt(t *testing.T) {
	directory := initFactory(t)
	manifest, _, err := factory.LoadManifest(filepath.Join(directory, "factory"))
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("factory loads: 1 pipeline, 6 agents, 0 automations\n%d files from %s: replaces %d\n", len(manifest.Files), filepath.Join(directory, "factory"), len(manifest.Files))
	exitCode, stdout, stderr := factoryCheck(t)
	if exitCode != 0 || stdout != want || stderr != "" {
		t.Fatalf("exit = %d, stdout = %q, stderr = %q", exitCode, stdout, stderr)
	}
}

func TestFactoryCheckNamesEveryBadAgentFileAndTheKey(t *testing.T) {
	directory := initFactory(t)
	writeConfigFile(t, directory, "factory/agents/review.md", "---\nharness: claude\ncolour: red\n---\nReview.\n")
	exitCode, stdout, stderr := factoryCheck(t)
	if exitCode != 1 || stdout != "" || !strings.Contains(stderr, "agents/review.md: front matter") || !strings.Contains(stderr, "colour") {
		t.Fatalf("exit = %d, stdout = %q, stderr = %q", exitCode, stdout, stderr)
	}
	if strings.Contains(stderr, directory) {
		t.Fatalf("stderr names the factory's path on this machine: %q", stderr)
	}

	writeConfigFile(t, directory, "factory/agents/publish.md", "no front matter\n")
	exitCode, _, stderr = factoryCheck(t)
	for _, want := range []string{"\nagents/publish.md: must start with ---", "\nagents/review.md: front matter"} {
		if exitCode != 1 || !strings.Contains(stderr, want) {
			t.Errorf("exit = %d, stderr = %q, want it to say %q on a line of its own", exitCode, stderr, want)
		}
	}
}

func TestFactoryCheckValidatesTheFactoryAgainstTheConfig(t *testing.T) {
	directory := initFactory(t)
	writeConfigFile(t, directory, "config.yaml", "server:\n  factory: factory\n  default_pipeline: ghost\n\ngithub:\n  handle: tsune-bot\n")
	exitCode, _, stderr := factoryCheck(t)
	if exitCode != 1 || !strings.Contains(stderr, `default_pipeline "ghost" is not in the factory`) {
		t.Fatalf("exit = %d, stderr = %q", exitCode, stderr)
	}
}

func TestFactoryCheckChecksAnotherDirectoryWithDir(t *testing.T) {
	directory := initFactory(t)
	if err := os.CopyFS(filepath.Join(directory, "candidate"), os.DirFS(filepath.Join(directory, "factory"))); err != nil {
		t.Fatal(err)
	}
	writeConfigFile(t, directory, "candidate/agents/review.md", "no front matter\n")
	if exitCode, stdout, stderr := factoryCheck(t); exitCode != 0 {
		t.Fatalf("the configured factory: exit = %d, stdout = %q, stderr = %q", exitCode, stdout, stderr)
	}
	exitCode, _, stderr := factoryCheck(t, "--dir", "candidate")
	if exitCode != 1 || !strings.Contains(stderr, "\nagents/review.md: must start with ---") {
		t.Fatalf("--dir candidate: exit = %d, stderr = %q", exitCode, stderr)
	}
}

func TestStartNamesEveryFactoryProblemAndTheCheckCommand(t *testing.T) {
	directory := initFactory(t)
	writeConfigFile(t, directory, "factory/agents/review.md", "no front matter\n")
	writeConfigFile(t, directory, "factory/agents/publish.md", "no front matter\n")
	var stderr bytes.Buffer
	exitCode := Execute(t.Context(), []string{"start"}, strings.NewReader(""), &bytes.Buffer{}, &stderr, "test")
	for _, want := range []string{"\nagents/publish.md: ", "\nagents/review.md: ", "\nRun tsune factory check to check a fix without starting"} {
		if exitCode == 0 || !strings.Contains(stderr.String(), want) {
			t.Errorf("exit = %d, stderr = %q, want %q", exitCode, stderr.String(), want)
		}
	}
}
