package cli

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/internal/fakegh"
	"github.com/LeonBerner/tsune/internal/identity"
)

func untracked(t *testing.T, repository string) string {
	t.Helper()
	runGitCLI(t, repository, "init", "--quiet")
	return runGitCLI(t, repository, "status", "--porcelain", "--untracked-files=all")
}

const (
	stateSettings  = "server:\n  listen: 127.0.0.1:0\ngithub:\n  handle: tsune-bot\n"
	stateElsewhere = "server:\n  listen: 127.0.0.1:0\n  database: other/jobs.db\ngithub:\n  handle: tsune-bot\n"
)

type stateUser struct {
	run  func(t *testing.T, directory string) (code int, output string)
	made []string
}

func stateUsers() map[string]stateUser {
	start := func(settings string) func(t *testing.T, directory string) (int, string) {
		return func(t *testing.T, directory string) (int, string) {
			t.Helper()
			writeConfigFile(t, directory, "factory/pipelines/default.yaml", "description: Test.\nsteps:\n  - name: work\n    run: \"true\"\n")
			return runUntilListening(t, "start", "--config", writeConfigFile(t, directory, "config.yaml", settings))
		}
	}
	return map[string]stateUser{
		"init": {func(t *testing.T, directory string) (int, string) {
			return runUntilListening(t, "init", directory)
		}, []string{"runner.token"}},
		"start":                             {start(stateSettings), []string{"jobs.db", "commands.token", "control-plane.json"}},
		"start with the database elsewhere": {start(stateElsewhere), []string{"commands.token", "control-plane.json"}},
		"token create": {func(t *testing.T, directory string) (int, string) {
			return runUntilListening(t, "token", "create", "me", "--config", writeConfigFile(t, directory, "config.yaml", stateSettings))
		}, []string{"jobs.db"}},
		"runner start with its token elsewhere": {func(t *testing.T, directory string) (int, string) {
			token := writeConfigFile(t, t.TempDir(), "token", "token\n")
			return runRunnerOnce(t, writeConfigFile(t, directory, "runner.yaml", "control_plane: http://127.0.0.1:1\ntoken_file: "+token+"\n"))
		}, []string{"runner"}},
	}
}

func runUntilListening(t *testing.T, args ...string) (code int, output string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	stderr := &cancelOnListen{cancel: cancel}
	code = Execute(ctx, args, strings.NewReader(""), &bytes.Buffer{}, stderr, "test")
	return code, stderr.body.String()
}

func runRunnerOnce(t *testing.T, configPath string) (code int, output string) {
	t.Helper()
	t.Setenv("GH_TOKEN", "fixture")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stderr bytes.Buffer
	code = Execute(ctx, []string{"runner", "start", "--config=" + configPath}, strings.NewReader(""), &bytes.Buffer{}, &stderr, "test")
	return code, stderr.String()
}

func hidesEverything(t *testing.T, gitignore string) bool {
	t.Helper()
	body, err := os.ReadFile(gitignore)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return slices.Contains(strings.Split(string(body), "\n"), "*")
}

func TestGitNeverSeesTheStateFolder(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o022))
	holds := func(name, body string) func(t *testing.T, directory string) {
		return func(t *testing.T, directory string) { writeConfigFile(t, directory, "state/"+name, body) }
	}
	for name, user := range stateUsers() {
		for before, prepare := range map[string]func(t *testing.T, directory string){
			"no folder": func(*testing.T, string) {},
			"an empty folder": func(t *testing.T, directory string) {
				if err := os.Mkdir(filepath.Join(directory, "state"), 0o700); err != nil {
					t.Fatal(err)
				}
			},
			"an empty .gitignore from a crash": holds(".gitignore", ""),
			"a blank .gitignore":               holds(".gitignore", " \n\n"),
			"what Finder writes":               holds(".DS_Store", "Finder"),
			"what a new volume has":            holds("lost+found/.keep", ""),
		} {
			t.Run(name+" with "+before, func(t *testing.T) {
				fakegh.Install(t, "tsune-bot")
				directory := t.TempDir()
				state := filepath.Join(directory, "state")
				prepare(t, directory)

				if code, output := user.run(t, directory); code != 0 {
					t.Fatalf("the command exits with %d:\n%s", code, output)
				}

				for _, made := range user.made {
					if _, err := os.Stat(filepath.Join(state, made)); err != nil {
						t.Fatalf("the command did not write to the state folder, so the test proves nothing: %v", err)
					}
				}
				if !hidesEverything(t, filepath.Join(state, ".gitignore")) {
					t.Error("state/.gitignore does not hide the folder")
				}
				if seen := untracked(t, directory); strings.Contains(seen, "state/") {
					t.Errorf("git offers to commit the state:\n%s", seen)
				}
				if mode := modeOf(t, state); mode&0o066 != 0 {
					t.Errorf("state has mode %o, want a folder that other users cannot list or change", mode)
				}
				if mode := modeOf(t, filepath.Join(state, ".gitignore")); mode != 0o644 {
					t.Errorf("state/.gitignore has mode %o, want 644, so that git of another user can read it", mode)
				}
				if _, err := os.Lstat(filepath.Join(directory, ".gitignore")); name != "init" && !os.IsNotExist(err) {
					t.Errorf("err = %v, want no .gitignore beside the files of the person", err)
				}
			})
		}
	}
}

func modeOf(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestGitOfAnotherUserCanReadTheRuleAlsoWithTheUmaskOfAService(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o077))
	for name, user := range stateUsers() {
		t.Run(name, func(t *testing.T) {
			fakegh.Install(t, "tsune-bot")
			directory := t.TempDir()
			if code, output := user.run(t, directory); code != 0 {
				t.Fatalf("the command exits with %d:\n%s", code, output)
			}
			if mode := modeOf(t, filepath.Join(directory, "state", ".gitignore")); mode != 0o644 {
				t.Errorf("state/.gitignore has mode %o, want 644", mode)
			}
		})
	}
}

func TestOnlyStepUsersMakeARunnerOpenItsStateFolderToPassThrough(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o022))
	for settings, want := range map[string]fs.FileMode{"": 0o700, "step_users: [tsune-no-such-user]\n": 0o711} {
		t.Run(want.String(), func(t *testing.T) {
			if settings != "" && runtime.GOOS != "linux" {
				t.Skip("step_users needs Linux")
			}
			directory := t.TempDir()
			token := writeConfigFile(t, t.TempDir(), "token", "token\n")

			_, output := runRunnerOnce(t, writeConfigFile(t, directory, "runner.yaml", "control_plane: http://127.0.0.1:1\ntoken_file: "+token+"\nslots: 1\n"+settings))

			if _, err := os.Stat(filepath.Join(directory, "state")); err != nil {
				t.Fatalf("the runner made no state folder: %v\n%s", err, output)
			}
			if mode := modeOf(t, filepath.Join(directory, "state")); mode != want {
				t.Errorf("state has mode %o, want %o", mode, want)
			}
		})
	}
}

func TestACloneOfTheConfigurationHidesATokenBeforeTheFirstCommand(t *testing.T) {
	directory := inTempDirectory(t)
	if code, output := runUntilListening(t, "init"); code != 0 {
		t.Fatalf("init exits with %d:\n%s", code, output)
	}
	runGitCLI(t, directory, "init", "--quiet")
	runGitCLI(t, directory, "add", "--all")
	runGitCLI(t, directory, "commit", "--quiet", "--message", "Tsune")
	clone := filepath.Join(t.TempDir(), "clone")
	runGitCLI(t, directory, "clone", "--quiet", directory, clone)
	if _, err := os.Lstat(filepath.Join(clone, "state")); !os.IsNotExist(err) {
		t.Fatalf("err = %v, want no state in the clone", err)
	}

	writeConfigFile(t, clone, "state/runner.token", "token\n")

	if seen := untracked(t, clone); seen != "" {
		t.Errorf("git offers to commit the token of this clone:\n%s", seen)
	}
}

func TestInitHidesTheStateFolderInTheGitignoreOfTheConfigurationOnce(t *testing.T) {
	for name, test := range map[string]struct{ before, want string }{
		"no file":             {"", "/state/\n"},
		"no line end":         {"node_modules", "node_modules\n/state/\n"},
		"the rule":            {"/state/\nnode_modules\n", "/state/\nnode_modules\n"},
		"a rule of a person":  {"state/\n", "state/\n"},
		"a name without a /":  {"state\n", "state\n"},
		"a rule for one file": {"state/jobs.db\n", "state/jobs.db\n/state/\n"},
	} {
		t.Run(name, func(t *testing.T) {
			directory := inTempDirectory(t)
			if test.before != "" {
				writeConfigFile(t, directory, ".gitignore", test.before)
			}
			for range 2 {
				if code, output := runUntilListening(t, "init"); code != 0 {
					t.Fatalf("init exits with %d:\n%s", code, output)
				}
			}
			if got, err := os.ReadFile(filepath.Join(directory, ".gitignore")); err != nil || string(got) != test.want {
				t.Errorf(".gitignore = %q, err = %v; want %q", got, err, test.want)
			}
		})
	}
}

func describeTree(t *testing.T, directory string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		body := ""
		if info.Mode().IsRegular() {
			read, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			body = string(read)
		}
		tree[path] = info.Mode().String() + " " + body
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestTsuneLeavesAStateFolderOfAPersonAlone(t *testing.T) {
	for theirs, test := range map[string]struct {
		files map[string]string
		says  []string
	}{
		"files and no .gitignore":            {map[string]string{"store.ts": "export {}\n"}, []string{"another folder", ".gitignore"}},
		"files and a blank .gitignore":       {map[string]string{"store.ts": "export {}\n", ".gitignore": ""}, []string{"another folder", ".gitignore"}},
		"code in a folder runner":            {map[string]string{"runner/main.go": "package main\n"}, []string{"another folder", ".gitignore"}},
		"a database of another program":      {map[string]string{"jobs.db": ""}, []string{"another folder", ".gitignore"}},
		"a database and a blank .gitignore":  {map[string]string{"jobs.db": "", ".gitignore": ""}, []string{"another folder", ".gitignore"}},
		"files beside what Finder writes":    {map[string]string{"store.ts": "export {}\n", ".DS_Store": "Finder"}, []string{"another folder", ".gitignore"}},
		"a .gitignore that keeps the folder": {map[string]string{".gitignore": "*\n!.gitignore\n"}, []string{filepath.Join("state", ".gitignore"), "!"}},
		"a .gitignore that shows all again":  {map[string]string{".gitignore": "*\n!*\n", "runner.token": "token\n"}, []string{filepath.Join("state", ".gitignore"), "!"}},
		"a ! before the line *":              {map[string]string{".gitignore": "!notes.md\n*\n"}, []string{filepath.Join("state", ".gitignore"), "!"}},
		"a .gitignore that hides less":       {map[string]string{".gitignore": "*.log\n"}, []string{filepath.Join("state", ".gitignore")}},
		"a .gitignore that shows the tokens": {map[string]string{".gitignore": "*.log\n", "runner.token": "token\n"}, []string{filepath.Join("state", ".gitignore")}},
	} {
		for name, user := range stateUsers() {
			t.Run(name+" with "+theirs, func(t *testing.T) {
				fakegh.Install(t, "tsune-bot")
				directory := t.TempDir()
				state := filepath.Join(directory, "state")
				for file, body := range test.files {
					writeConfigFile(t, state, file, body)
				}
				changeMode(t, state, 0o755)
				before := describeTree(t, state)

				code, output := user.run(t, directory)

				if code == 0 || strings.Contains(output, "listening on") {
					t.Errorf("the command exits with %d, want it to stop:\n%s", code, output)
				}
				for _, want := range append(test.says, state) {
					if !strings.Contains(output, want) {
						t.Errorf("the message does not say %q:\n%s", want, output)
					}
				}
				if after := describeTree(t, state); !maps.Equal(before, after) {
					t.Errorf("the command changed the folder of the person:\nbefore %v\nafter  %v", before, after)
				}
				if _, err := os.Lstat(filepath.Join(directory, ".gitignore")); !os.IsNotExist(err) {
					t.Errorf("err = %v, want no rule that hides the folder of the person", err)
				}
			})
		}
	}
}

func TestInitGivesAMovedInstallationANewRunnerToken(t *testing.T) {
	directory := inTempDirectory(t)
	database := func(folder string) string {
		return "server:\n  database: " + folder + "/jobs.db\ngithub:\n  handle: tsune-bot\n"
	}
	mustInit := func() {
		t.Helper()
		if code, output := runUntilListening(t, "init"); code != 0 {
			t.Fatalf("init exits with %d:\n%s", code, output)
		}
	}
	rename := func(from, to string) {
		t.Helper()
		if err := os.Rename(filepath.Join(directory, from), filepath.Join(directory, to)); err != nil {
			t.Fatal(err)
		}
	}
	tokenIn := func(folder string) string {
		t.Helper()
		body, err := os.ReadFile(filepath.Join(directory, folder, "runner.token"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(body))
	}
	runnerOf := func(token string) (name string) {
		t.Helper()
		db, err := openDatabase(&commandOptions{configPath: filepath.Join(directory, "config.yaml")})
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		auth, err := identityOn(db).Authenticate(t.Context(), token)
		if errors.Is(err, identity.ErrNotFound) {
			return ""
		}
		if err != nil || auth.Role != identity.RoleRunner {
			t.Fatalf("role = %q, err = %v; want a runner", auth.Role, err)
		}
		return auth.Name
	}
	writeConfigFile(t, directory, "config.yaml", database("state"))
	mustInit()
	old := tokenIn("state")
	if got := runnerOf(old); got != "local" {
		t.Fatalf("the first token is of %q, want local", got)
	}
	rename("state", ".jidoka")

	writeConfigFile(t, directory, "config.yaml", database(".jidoka"))
	mustInit()
	rename("state", "state-before-move")
	rename(".jidoka", "state")
	writeConfigFile(t, directory, "config.yaml", database("state"))
	if runnerOf(old) != "" {
		t.Fatal("init before the move did not revoke the old token, so the page gives advice that nobody needs")
	}
	removeFile(t, filepath.Join(directory, "state", "runner.token"))
	mustInit()

	if got := runnerOf(tokenIn("state")); got != "local" {
		t.Errorf("the new token is of %q, want the runner local", got)
	}
}

func TestALinkInPlaceOfTheRuleStopsEachCommand(t *testing.T) {
	for kind, body := range map[string]string{"a rule": "*\n", "a blank file": "", "nothing": "none"} {
		for name, user := range stateUsers() {
			t.Run(name+" with a link to "+kind, func(t *testing.T) {
				fakegh.Install(t, "tsune-bot")
				directory, elsewhere := t.TempDir(), t.TempDir()
				target := filepath.Join(elsewhere, "rules")
				if body != "none" {
					writeConfigFile(t, elsewhere, "rules", body)
				}
				state := filepath.Dir(writeConfigFile(t, directory, "state/runner.token", "token\n"))
				if err := os.Symlink(target, filepath.Join(state, ".gitignore")); err != nil {
					t.Fatal(err)
				}
				changeMode(t, state, 0o755)
				before, outside := describeTree(t, state), describeTree(t, elsewhere)

				code, output := user.run(t, directory)

				if code == 0 || strings.Contains(output, "listening on") {
					t.Errorf("the command exits with %d, want it to stop, because git does not follow the link:\n%s", code, output)
				}
				if !strings.Contains(output, filepath.Join(state, ".gitignore")) {
					t.Errorf("the message does not name the link:\n%s", output)
				}
				if after := describeTree(t, state); !maps.Equal(before, after) {
					t.Errorf("the command changed the folder:\nbefore %v\nafter  %v", before, after)
				}
				if after := describeTree(t, elsewhere); !maps.Equal(outside, after) {
					t.Errorf("the command wrote through the link:\nbefore %v\nafter  %v", outside, after)
				}
			})
		}
	}
}

func TestTsuneKnowsItsOwnStateFolder(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"a runner token":                   {"runner.token": "token\n"},
		"a token for the commands":         {"commands.token": "token\n"},
		"the address of a server":          {"control-plane.json": "{}\n"},
		"a token and an empty .gitignore":  {"runner.token": "token\n", ".gitignore": ""},
		"a token beside other files":       {"commands.token": "token\n", "jobs.db": "", "jobs-before-upgrade.db": ""},
		"a key in a folder that git skips": {"github-app.pem": "key\n", ".gitignore": "*\n"},
		"other rules beside the line *":    {"notes.md": "Ours.\n", ".gitignore": "# Ours!\n\n*.tmp\n*\n"},
	} {
		t.Run(name, func(t *testing.T) {
			fakegh.Install(t, "tsune-bot")
			directory := t.TempDir()
			for file, body := range files {
				writeConfigFile(t, directory, "state/"+file, body)
			}

			if code, output := stateUsers()["start"].run(t, directory); code != 0 {
				t.Fatalf("start exits with %d:\n%s", code, output)
			}

			if seen := untracked(t, directory); strings.Contains(seen, "state/") {
				t.Errorf("git offers to commit the state:\n%s", seen)
			}
		})
	}
}

func TestARunnerStartsWithAStateFolderThatNobodyCanWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to every folder")
	}
	directory := t.TempDir()
	state := filepath.Dir(writeConfigFile(t, directory, "state/runner.token", "token\n"))
	configPath := writeConfigFile(t, directory, "runner.yaml", "control_plane: http://127.0.0.1:1\ndata_directory: "+filepath.Join(t.TempDir(), "data")+"\n")
	changeMode(t, state, 0o500)
	t.Cleanup(func() { changeMode(t, state, 0o700) })

	code, output := runRunnerOnce(t, configPath)

	if code != 0 || !strings.Contains(output, "tsune: warning: ") || !strings.Contains(output, state) {
		t.Errorf("runner start exits with %d, want a start with a warning about %s:\n%s", code, state, output)
	}
}

func TestTsuneKeepsTheGitignoreThatAPersonWrote(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	configPath := writeStartConfig(t)
	directory := filepath.Dir(configPath)
	files := map[string]string{".gitignore": "node_modules\n/state/\n", "state/.gitignore": "# Ours\n*\n*.tmp\n"}
	for name, body := range files {
		writeConfigFile(t, directory, name, body)
	}

	startAndStop(t, configPath)
	if code := Execute(t.Context(), []string{"init", directory}, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}, "test"); code != 0 {
		t.Fatalf("init exits with %d", code)
	}

	for name, want := range files {
		if got, err := os.ReadFile(filepath.Join(directory, filepath.FromSlash(name))); err != nil || string(got) != want {
			t.Errorf("%s = %q, err = %v; want what the person wrote", name, got, err)
		}
	}
}

func TestARunnerWithItsTokenAndDataElsewhereWritesNothingBesideItsSettings(t *testing.T) {
	elsewhere, directory := t.TempDir(), t.TempDir()
	token := writeConfigFile(t, elsewhere, "token", "token\n")
	configPath := writeConfigFile(t, directory, "runner.yaml", "control_plane: http://127.0.0.1:1\ntoken_file: "+token+"\ndata_directory: "+filepath.Join(elsewhere, "data")+"\n")

	if code, output := runRunnerOnce(t, configPath); code != 0 {
		t.Fatalf("runner start exits with %d:\n%s", code, output)
	}

	if entries, err := os.ReadDir(directory); err != nil || len(entries) != 1 {
		t.Errorf("the folder holds %v, err = %v; want only runner.yaml, because it can be a mount that nobody can write", entries, err)
	}
}
