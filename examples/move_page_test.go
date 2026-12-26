package examples_test

import (
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var shellBlock = regexp.MustCompile("(?ms)^ *```sh\n(.*?)^ *```$")

var asideOnTheMovePage = regexp.MustCompile("sqlite3|state-before-move|tsune init")

func moveOfTheConfigurationFolder(t *testing.T) (section string, blocks []string) {
	t.Helper()
	page, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "move-from-jidoka.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(page), "\n## Move the configuration folder\n")
	if !found {
		t.Fatal("the page has no section about the configuration folder")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	for _, block := range shellBlock.FindAllStringSubmatch(section, -1) {
		blocks = append(blocks, block[1])
	}
	return section, blocks
}

func commandsOfTheMovePage(t *testing.T) string {
	t.Helper()
	_, blocks := moveOfTheConfigurationFolder(t)
	commands := slices.DeleteFunc(blocks, asideOnTheMovePage.MatchString)
	if len(commands) == 0 {
		t.Fatal("the section has no commands")
	}
	return strings.Join(commands, "\n")
}

func blockOfTheMovePage(t *testing.T, command string) string {
	t.Helper()
	_, blocks := moveOfTheConfigurationFolder(t)
	at := slices.IndexFunc(blocks, func(block string) bool { return strings.Contains(block, command) })
	if at < 0 {
		t.Fatalf("the page has no block with %q", command)
	}
	return blocks[at]
}

func renameOfTheMovePage(t *testing.T) string {
	t.Helper()
	return blockOfTheMovePage(t, "mv .jidoka ")
}

func writeFiles(t *testing.T, folder string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(folder, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func readFiles(t *testing.T, folder string) map[string]string {
	t.Helper()
	files := map[string]string{}
	if err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, err := filepath.Rel(folder, path)
		if err != nil {
			return err
		}
		body, err := os.ReadFile(path)
		files[filepath.ToSlash(name)] = string(body)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

func inShell(t *testing.T, folder, commands string) (output string) {
	t.Helper()
	command := exec.Command("sh", "-c", commands)
	command.Dir = folder
	command.Env = append(os.Environ(), "HOME="+t.TempDir(), "GIT_CONFIG_GLOBAL="+os.DevNull)
	out, _ := command.CombinedOutput()
	return string(out)
}

func TestTheMovePageKeepsTheStateOutOfGit(t *testing.T) {
	commands := commandsOfTheMovePage(t)
	for _, line := range []string{"/.jidoka/", ".jidoka/", "/.jidoka", ".jidoka", ".jidoka/*", "/.jidoka/*"} {
		t.Run(line, func(t *testing.T) {
			home := t.TempDir()
			folder := filepath.Join(home, "configuration")
			writeFiles(t, folder, map[string]string{
				".gitignore":           "node_modules\n" + line + "\n",
				"config.yaml":          "server:\n  database: .jidoka/jobs.db\n",
				"runner.yaml":          "token_file: .jidoka/runner.token\ndata_directory: .jidoka/runner\n",
				"factory/rules.md":     "Jidoka runs this.\n",
				".jidoka/jobs.db":      "",
				".jidoka/runner.token": "token\n",
			})
			run := func(directory, name string, args ...string) string {
				t.Helper()
				command := exec.Command(name, args...)
				command.Dir = directory
				command.Env = append(os.Environ(), "HOME="+home, "GIT_CONFIG_GLOBAL="+os.DevNull)
				out, err := command.CombinedOutput()
				if err != nil {
					t.Fatalf("%s: %v\n%s", name, err, out)
				}
				return strings.TrimSpace(string(out))
			}

			printed := strings.Split(run(folder, "sh", "-c", commands+"\npwd -P"), "\n")
			moved := printed[len(printed)-1]

			token, err := os.ReadFile(filepath.Join(moved, "state", "runner.token"))
			if err != nil || string(token) != "token\n" {
				t.Fatalf("token = %q, err = %v; want the state in the folder state", token, err)
			}
			for name, want := range map[string]string{"config.yaml": "database: state/jobs.db", "runner.yaml": "token_file: state/runner.token"} {
				if body, err := os.ReadFile(filepath.Join(moved, name)); err != nil || !strings.Contains(string(body), want) {
					t.Errorf("%s = %q, err = %v; want %q", name, body, err, want)
				}
			}
			run(moved, "git", "init", "--quiet")
			if seen := run(moved, "git", "status", "--porcelain", "--untracked-files=all"); strings.Contains(seen, "state/") {
				t.Errorf("git offers to commit the state:\n%s", seen)
			}
			if body, err := os.ReadFile(filepath.Join(moved, "state", ".gitignore")); err != nil || string(body) != "*\n" {
				t.Errorf("state/.gitignore = %q, err = %v; want the rule that marks the folder as the state of Tsune", body, err)
			}
			_ = os.Remove(filepath.Join(moved, "state", ".gitignore"))
			if seen := run(moved, "git", "status", "--porcelain", "--untracked-files=all"); strings.Contains(seen, "state/") {
				t.Errorf("the old line %q does not become a rule that hides the state:\n%s", line, seen)
			}
		})
	}
}

func TestTheMovePageLeavesAStateFolderThatExistsAlone(t *testing.T) {
	rename := renameOfTheMovePage(t)
	for name, files := range map[string]map[string]string{
		"a state of a first start": {"state/.gitignore": "*\n", "state/jobs.db": "new", "state/commands.token": "new"},
		"a state with other rules": {"state/.gitignore": "*.log\n"},
	} {
		t.Run(name, func(t *testing.T) {
			folder := t.TempDir()
			writeFiles(t, folder, map[string]string{".jidoka/jobs.db": "old", ".jidoka/runner.token": "old"})
			writeFiles(t, folder, files)
			before := readFiles(t, folder)

			output := inShell(t, folder, rename)

			if after := readFiles(t, folder); !maps.Equal(before, after) {
				t.Errorf("the folder holds %v, want what it had: %v", after, before)
			}
			if output == "" {
				t.Error("the command says nothing, so a person goes on with an empty state and thinks that the old jobs are lost")
			}
		})
	}
}

func TestTheRenameOfTheMovePageSaysThatItIsDone(t *testing.T) {
	rename := renameOfTheMovePage(t)
	folder, both := t.TempDir(), t.TempDir()
	writeFiles(t, folder, map[string]string{".jidoka/jobs.db": "live", ".jidoka/runner.token": "live"})
	writeFiles(t, both, map[string]string{".jidoka/jobs.db": "old", "state/jobs.db": "new"})
	inShell(t, folder, rename)
	before := readFiles(t, folder)
	if before["state/jobs.db"] != "live" {
		t.Fatalf("the folder holds %v, want the database in state", before)
	}

	again, conflict := inShell(t, folder, rename), inShell(t, both, rename)

	if after := readFiles(t, folder); !maps.Equal(before, after) {
		t.Errorf("the folder holds %v, want what it had: %v", after, before)
	}
	if again == "" || again == conflict {
		t.Errorf("the second run says %q, and a state of a start before the move gives %q; want two different answers, because only one of them needs a step", again, conflict)
	}
}

func TestTheMovePageKeepsAStateFromBeforeTheMove(t *testing.T) {
	aside := blockOfTheMovePage(t, "mv state state-before-move")
	folder := t.TempDir()
	writeFiles(t, folder, map[string]string{
		".gitignore":  "/.jidoka/\n/state/\n",
		"config.yaml": "server:\n  database: .jidoka/jobs.db\n", "runner.yaml": "token_file: .jidoka/runner.token\n",
		".jidoka/jobs.db": "old", ".jidoka/runner.token": "old", ".jidoka/commands.token": "old",
		"state/.gitignore": "*\n", "state/jobs.db": "new", "state/runner.token": "new", "state/commands.token": "new",
	})

	commands := commandsOfTheMovePage(t)
	inShell(t, folder, renameOfTheMovePage(t))
	inShell(t, folder, aside)
	inShell(t, folder, commands)

	after := readFiles(t, folder)
	for _, name := range []string{"jobs.db", "runner.token", "commands.token"} {
		if after["state/"+name] != "old" || after["state-before-move/"+name] != "new" {
			t.Errorf("%s is %q in state and %q in state-before-move, want old and new", name, after["state/"+name], after["state-before-move/"+name])
		}
	}
	seen := inShell(t, folder, "git init --quiet && git status --porcelain --untracked-files=all")
	if !strings.Contains(seen, "config.yaml") || strings.Contains(seen, "state") {
		t.Errorf("git offers this, want the configuration and no state:\n%s", seen)
	}
}

func oldInstallation() map[string]string {
	return map[string]string{
		"config.yaml":     "server:\n  database: .jidoka/jobs.db\ngithub:\n  app:\n    private_key_file: .jidoka/github-app.pem\n",
		"runner.yaml":     "token_file: .jidoka/runner.token\ndata_directory: .jidoka/runner\n",
		".jidoka/jobs.db": "old", ".jidoka/runner.token": "old",
	}
}

func wantSettingsForState(t *testing.T, folder string) {
	t.Helper()
	files := readFiles(t, folder)
	for name, want := range map[string]string{"config.yaml": "database: state/jobs.db", "runner.yaml": "token_file: state/runner.token"} {
		if !strings.Contains(files[name], want) || strings.Contains(files[name], ".jidoka") {
			t.Errorf("%s is %q, want %q and no .jidoka", name, files[name], want)
		}
	}
}

func TestAStopAfterTheRenameOfTheMovePageLeavesSettingsForTheNewName(t *testing.T) {
	folder := t.TempDir()
	writeFiles(t, folder, oldInstallation())

	inShell(t, folder, renameOfTheMovePage(t))

	wantSettingsForState(t, folder)
	if files := readFiles(t, folder); files["state/jobs.db"] != "old" || files["state/runner.token"] != "old" {
		t.Errorf("the folder holds %v, want the old jobs and token in state", files)
	}
}

func TestARenameThatFailsKeepsTheOldJobsAndCanRunAgain(t *testing.T) {
	rename := renameOfTheMovePage(t)
	for program, settingsChange := range map[string]bool{"perl": false, "mv": true} {
		t.Run(program, func(t *testing.T) {
			folder, broken := t.TempDir(), t.TempDir()
			writeFiles(t, folder, oldInstallation())
			if err := os.WriteFile(filepath.Join(broken, program), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
				t.Fatal(err)
			}

			inShell(t, folder, "PATH='"+broken+"':\"$PATH\"\n"+rename)

			if files := readFiles(t, folder); files[".jidoka/jobs.db"] != "old" || files["state/jobs.db"] != "" {
				t.Errorf("the folder holds %v, want the old jobs in .jidoka", files)
			}
			if settingsChange {
				wantSettingsForState(t, folder)
			}

			inShell(t, folder, rename)

			wantSettingsForState(t, folder)
			if files := readFiles(t, folder); files["state/jobs.db"] != "old" {
				t.Errorf("after the second run the folder holds %v, want the old jobs in state", files)
			}
		})
	}
}

func TestToPutAStateAsideASecondTimeChangesNothing(t *testing.T) {
	aside := blockOfTheMovePage(t, "mv state state-before-move")
	for stop, done := range map[string][]string{
		"after the state is aside":    {},
		"after another early start":   {"mkdir state && echo later > state/commands.token"},
		"after the rename":            {renameOfTheMovePage(t)},
		"after all steps":             {renameOfTheMovePage(t), commandsOfTheMovePage(t)},
		"after the old state is gone": {commandsOfTheMovePage(t), "rm -r state-before-move"},
	} {
		t.Run(stop, func(t *testing.T) {
			folder := t.TempDir()
			writeFiles(t, folder, oldInstallation())
			writeFiles(t, folder, map[string]string{"state/.gitignore": "*\n", "state/jobs.db": "new", "state/runner.token": "new"})
			inShell(t, folder, aside)
			if files := readFiles(t, folder); files["state-before-move/jobs.db"] != "new" || files[".jidoka/jobs.db"] != "old" {
				t.Fatalf("the folder holds %v, want the new state aside and the old jobs in place", files)
			}
			for _, commands := range done {
				inShell(t, folder, commands)
			}
			before := readFiles(t, folder)

			output := inShell(t, folder, aside)

			if after := readFiles(t, folder); !maps.Equal(before, after) {
				t.Errorf("the folder holds %v, want what it had: %v", after, before)
			}
			if output == "" {
				t.Error("the command does not say that it changed nothing")
			}
		})
	}
}

func TestTheMovePageDeletesNoState(t *testing.T) {
	section, blocks := moveOfTheConfigurationFolder(t)
	deletes := regexp.MustCompile(`\b(rm|rmdir|unlink|shred|truncate)\b|-delete\b|git clean`)
	for _, block := range blocks {
		for line := range strings.Lines(block) {
			if deletes.MatchString(line) && !strings.Contains(line, "state/runner.token") && !strings.Contains(line, "unedited.txt") {
				t.Errorf("a command deletes files: %s", line)
			}
		}
	}
	advice := regexp.MustCompile("(?i)\\b(delete|remove)\\b.*(that folder|the folder|`state/?`|`\\.jidoka/?`)")
	for _, sentence := range strings.Split(strings.Join(strings.Fields(section), " "), ". ") {
		if advice.MatchString(sentence) && !regexp.MustCompile(`(?i)\b(not|never)\b`).MatchString(sentence) {
			t.Errorf("the page tells a person to delete a state: %s", sentence)
		}
	}

	commands := commandsOfTheMovePage(t)
	for name, files := range map[string]map[string]string{
		"before the move":          {".jidoka/jobs.db": "old"},
		"after the move":           {"state/jobs.db": "live", "state/.gitignore": "*\n"},
		"a start before the move":  {".jidoka/jobs.db": "old", "state/jobs.db": "new", "state/.gitignore": "*\n"},
		"a state kept from before": {"state/jobs.db": "live", "state-before-move/jobs.db": "new"},
	} {
		t.Run(name, func(t *testing.T) {
			folder := t.TempDir()
			writeFiles(t, folder, files)
			inShell(t, folder, commands)
			inShell(t, folder, commands)
			kept := slices.Collect(maps.Values(readFiles(t, folder)))
			for file, body := range files {
				if !slices.Contains(kept, body) {
					t.Errorf("the content of %s is gone", file)
				}
			}
		})
	}
}
