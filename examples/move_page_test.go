package examples_test

import (
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var shellBlock = regexp.MustCompile("(?ms)^ *```sh\n(.*?)^ *```$")

func commandsOfTheMovePage(t *testing.T) string {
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
	var commands []string
	for _, block := range shellBlock.FindAllStringSubmatch(section, -1) {
		if !strings.Contains(block[1], "sqlite3") {
			commands = append(commands, block[1])
		}
	}
	if len(commands) == 0 {
		t.Fatal("the section has no commands")
	}
	return strings.Join(commands, "\n")
}

func TestTheMovePageKeepsTheStateOutOfGit(t *testing.T) {
	commands := commandsOfTheMovePage(t)
	for _, line := range []string{"/.jidoka/", ".jidoka/", "/.jidoka", ".jidoka", ".jidoka/*", "/.jidoka/*"} {
		t.Run(line, func(t *testing.T) {
			home := t.TempDir()
			folder := filepath.Join(home, "configuration")
			for name, body := range map[string]string{
				".gitignore":           "node_modules\n" + line + "\n",
				"config.yaml":          "server:\n  database: .jidoka/jobs.db\n",
				"runner.yaml":          "token_file: .jidoka/runner.token\ndata_directory: .jidoka/runner\n",
				"factory/rules.md":     "Jidoka runs this.\n",
				".jidoka/jobs.db":      "",
				".jidoka/runner.token": "token\n",
			} {
				path := filepath.Join(folder, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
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
	page, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "move-from-jidoka.md"))
	if err != nil {
		t.Fatal(err)
	}
	var rename string
	for _, block := range shellBlock.FindAllStringSubmatch(string(page), -1) {
		if strings.Contains(block[1], "mv .jidoka ") {
			rename = block[1]
		}
	}
	if rename == "" {
		t.Fatal("the page has no command that renames the state folder")
	}
	for name, files := range map[string]map[string]string{
		"a state of a first start": {"state/.gitignore": "*\n", "state/jobs.db": "new", "state/commands.token": "new"},
		"a state with other rules": {"state/.gitignore": "*.log\n"},
	} {
		t.Run(name, func(t *testing.T) {
			folder := t.TempDir()
			before := map[string]string{".jidoka/jobs.db": "old", ".jidoka/runner.token": "old"}
			for file, body := range files {
				before[file] = body
			}
			for file, body := range before {
				path := filepath.Join(folder, filepath.FromSlash(file))
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			command := exec.Command("sh", "-c", rename)
			command.Dir = folder
			out, _ := command.CombinedOutput()

			after := map[string]string{}
			if err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
				if err != nil || entry.IsDir() {
					return err
				}
				name, err := filepath.Rel(folder, path)
				if err != nil {
					return err
				}
				body, err := os.ReadFile(path)
				after[filepath.ToSlash(name)] = string(body)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(before, after) {
				t.Errorf("the folder holds %v, want what it had: %v", after, before)
			}
			if len(out) == 0 {
				t.Error("the command says nothing, so a person goes on with an empty state and thinks that the old jobs are lost")
			}
		})
	}
}
