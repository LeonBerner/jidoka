package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/tsune/internal/config"
)

func TestInitPutsTheTokenWhereTheRunnerReadsIt(t *testing.T) {
	newMachine(t)
	folder := t.TempDir()
	configPath := writeConfigFile(t, folder, "config.yaml", "server:\n  database: jobs.db\n")
	writeConfigFile(t, folder, "runner.yaml", "token_file: .tsune/runner.token\n")
	tokenFile := filepath.Join(folder, ".tsune", "runner.token")
	initAgain := func() (token string) {
		t.Helper()
		mustRun(t, "init", folder)
		body, err := os.ReadFile(tokenFile)
		if err != nil {
			t.Fatal(err)
		}
		if token = strings.TrimSpace(string(body)); !tokenWorks(t, configPath, token) {
			t.Error("the token that the runner reads does not work")
		}
		return token
	}

	if first := initAgain(); initAgain() != first {
		t.Error("a second init replaces a token that works")
	}
	if err := os.Remove(tokenFile); err != nil {
		t.Fatal(err)
	}
	initAgain()
	wantAbsent(t, filepath.Join(folder, "state", "runner.token"))
}

func TestInitWritesEachLoginThatTheServerTakes(t *testing.T) {
	for _, handle := range []string{"tsune-bot[bot]", "ana_b.c", "123", "null", "*"} {
		t.Run(handle, func(t *testing.T) {
			folder := newMachine(t)
			mustRun(t, "init", "--handle", handle)
			loaded, err := config.LoadConfig(filepath.Join(folder, "config.yaml"))
			if err != nil || loaded.GitHub.Handle != handle {
				t.Errorf("handle = %q, err = %v", loaded.GitHub.Handle, err)
			}
		})
	}
}

func TestInitThatCannotWriteTheTokenKeepsTheOldTokenWorking(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes in a folder that is closed to writes")
	}
	newMachine(t)
	folder := t.TempDir()
	configPath := writeConfigFile(t, folder, "config.yaml", "server:\n  database: jobs.db\n")
	writeConfigFile(t, folder, "runner.yaml", "token_file: keys/runner.token\n")
	tokenFile := filepath.Join(folder, "keys", "runner.token")
	mustRun(t, "init", folder)
	old, err := os.ReadFile(tokenFile)
	if err != nil {
		t.Fatal(err)
	}
	removeFile(t, tokenFile)
	changeMode(t, filepath.Dir(tokenFile), 0o500)

	code, output := run(t, "init", folder)

	changeMode(t, filepath.Dir(tokenFile), 0o700)
	if code == 0 {
		t.Fatalf("code = 0, want a failure:\n%s", output)
	}
	if !tokenWorks(t, configPath, strings.TrimSpace(string(old))) {
		t.Error("init ended the token that a runner on another machine can still have, and nobody has the new one")
	}
	mustRun(t, "init", folder)
	if made, err := os.ReadFile(tokenFile); err != nil || !tokenWorks(t, configPath, strings.TrimSpace(string(made))) {
		t.Errorf("after the next init the file holds %q, err = %v; want a token that works", made, err)
	}
}

func TestInitThatCannotMakeATokenLeavesNoFileForIt(t *testing.T) {
	newMachine(t)
	folder := t.TempDir()
	writeConfigFile(t, folder, "a-file", "")
	writeConfigFile(t, folder, "config.yaml", "server:\n  database: a-file/jobs.db\n")

	if code, output := run(t, "init", folder); code == 0 {
		t.Fatalf("code = 0, want a failure, because no database can be there:\n%s", output)
	}

	wantAbsent(t, filepath.Join(folder, "state", "runner.token"))
}

func TestInitWarnsAboutATokenThatGitShows(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "runner.token")
	for name, test := range map[string]struct {
		tokenFile string
		warns     bool
	}{
		"beside the settings":         {"runner.token", true},
		"in a folder beside them":     {"keys/runner.token", true},
		"in the state folder":         {"state/runner.token", false},
		"in a folder of the state":    {"state/keys/runner.token", false},
		"in another part of the disk": {outside, false},
	} {
		t.Run(name, func(t *testing.T) {
			newMachine(t)
			folder := t.TempDir()
			writeConfigFile(t, folder, "runner.yaml", "token_file: "+test.tokenFile+"\n")

			for _, turn := range []string{"first", "second"} {
				output := mustRun(t, "init", folder)
				warned := slices.ContainsFunc(slices.Collect(strings.Lines(output)), func(line string) bool {
					return strings.Contains(line, "warning: ") && strings.Contains(line, test.tokenFile) && strings.Contains(line, "git")
				})
				if warned != test.warns {
					t.Errorf("the %s init warned = %t, want %t:\n%s", turn, warned, test.warns, output)
				}
			}
		})
	}
}
