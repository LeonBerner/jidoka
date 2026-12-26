package cli

import (
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/fakegh"
)

func linesAboutANewDatabase(path, output string) (lines []string) {
	for line := range strings.Lines(output) {
		if strings.Contains(line, path) && strings.Contains(line, "new, empty database") {
			lines = append(lines, line)
		}
	}
	return lines
}

func wantOneLineAboutANewDatabase(t *testing.T, path, output string) {
	t.Helper()
	said := linesAboutANewDatabase(path, output)
	if len(said) != 1 {
		t.Fatalf("start says %q, want one line about the new, empty database at %s:\n%s", said, path, output)
	}
	if strings.Contains(said[0], "old jobs") {
		t.Errorf("start says %q, want only the path and that the database is new and empty", said[0])
	}
}

func TestStartSaysEachTimeThatItMakesADatabase(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, folder string) (database string, flags []string){
		"on a new machine": func(_ *testing.T, folder string) (string, []string) {
			return filepath.Join(folder, "state", "jobs.db"), nil
		},
		"in a folder that has settings": func(t *testing.T, folder string) (string, []string) {
			writeConfigFile(t, folder, "config.yaml", "github:\n  repositories: [owner/one]\n")
			return filepath.Join(folder, "state", "jobs.db"), nil
		},
		"beside the file that a flag names": func(t *testing.T, _ string) (string, []string) {
			path := writeConfigFile(t, t.TempDir(), "config.yaml", "")
			return filepath.Join(filepath.Dir(path), "state", "jobs.db"), []string{"--config", path}
		},
		"at a path in the settings": func(t *testing.T, folder string) (string, []string) {
			database := filepath.Join(t.TempDir(), "data", "jobs.db")
			writeConfigFile(t, folder, "config.yaml", "server:\n  database: "+database+"\n")
			return database, nil
		},
		"at the path in the variable": func(t *testing.T, _ string) (string, []string) {
			database := filepath.Join(t.TempDir(), "jobs.db")
			t.Setenv(config.DatabaseURLEnv, database)
			return database, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			folder := newMachine(t)
			fakegh.Install(t, "octo")
			database, flags := prepare(t, folder)
			start := append([]string{"start"}, flags...)

			first, second := mustRun(t, start...), mustRun(t, start...)

			wantOneLineAboutANewDatabase(t, database, first)
			if strings.Index(first, linesAboutANewDatabase(database, first)[0]) > strings.Index(first, "listening on") {
				t.Errorf("the line comes after the server listens:\n%s", first)
			}
			if again := linesAboutANewDatabase(database, second); len(again) != 0 {
				t.Errorf("the second start says %q, and the database has the jobs of the first", again)
			}
			removeFile(t, database)
			wantOneLineAboutANewDatabase(t, database, mustRun(t, start...))
		})
	}
}

func TestStartSaysThatItMadeADatabaseAlsoWhenTheOldServerHoldsTheAddress(t *testing.T) {
	folder := newMachine(t)
	fakegh.Install(t, "octo")
	old, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	t.Setenv(config.ListenEnv, old.Addr().String())

	code, output := run(t, "start")

	if code == 0 {
		t.Errorf("code = 0, want a failure:\n%s", output)
	}
	wantOneLineAboutANewDatabase(t, filepath.Join(folder, "state", "jobs.db"), output)
}

func TestAConfigFlagWithNoFileIsRefused(t *testing.T) {
	for _, command := range [][]string{
		{"start"}, {"reload"}, {"init"}, {"token", "list"}, {"token", "create", "me"}, {"setup", "check"}, {"runner", "start"}, {"eval", "report", "9c1e"},
	} {
		for _, flag := range [][]string{{"--config", ""}, {"--config="}} {
			t.Run(strings.Join(append(command, flag...), " "), func(t *testing.T) {
				folder := newMachine(t)
				fakegh.Install(t, "octo")

				code, output := run(t, append(command, flag...)...)

				if code == 0 || strings.Contains(output, "listening on") {
					t.Errorf("code = %d, want a refusal, because a variable that is not set gives an empty path:\n%s", code, output)
				}
				if !regexp.MustCompile(`--config\b.*\bempty\b|\bempty\b.*--config\b`).MatchString(output) {
					t.Errorf("the output does not say that --config is empty:\n%s", output)
				}
				wantAbsent(t, folder)
				if here, err := os.ReadDir("."); err != nil || len(here) != 0 {
					t.Errorf("the folder in which the person stands holds %v, err = %v; want nothing", here, err)
				}
			})
		}
	}
}

func TestABrokenLinkIsNamedAsALink(t *testing.T) {
	for name, test := range map[string]struct {
		file     string
		commands [][]string
	}{
		"the folder of Tsune":        {"", [][]string{{"start"}, {"init"}, {"token", "list"}, {"reload"}, {"setup", "check"}, {"runner", "start"}}},
		"the settings of the server": {"config.yaml", [][]string{{"start"}, {"token", "list"}, {"setup", "check"}}},
		"the settings of the runner": {"runner.yaml", [][]string{{"runner", "start"}}},
	} {
		for _, command := range test.commands {
			t.Run(name+" "+strings.Join(command, " "), func(t *testing.T) {
				folder := newMachine(t)
				fakegh.Install(t, "octo")
				target := filepath.Join(t.TempDir(), "gone")
				path := filepath.Join(folder, test.file)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}

				code, output := run(t, command...)

				if code == 0 {
					t.Errorf("code = 0, want a failure:\n%s", output)
				}
				wantAll(t, output, path, target)
				if !regexp.MustCompile(`\ba link\b`).MatchString(output) {
					t.Errorf("the output does not say that %s is a link, and ls shows a person that the name exists:\n%s", path, output)
				}
				wantAbsent(t, target)
			})
		}
	}
}

func TestEachCommandSaysThatItMakesADatabase(t *testing.T) {
	for name, command := range map[string][]string{
		"init":         {"init"},
		"token create": {"token", "create", "me"},
		"token list":   {"token", "list"},
		"user list":    {"user", "list"},
	} {
		t.Run(name, func(t *testing.T) {
			folder := newMachine(t)
			writeConfigFile(t, folder, "config.yaml", "")
			first, second := runApart(t, command...), runApart(t, command...)

			wantOneLineAboutANewDatabase(t, filepath.Join(folder, "state", "jobs.db"), first.stderr)
			if strings.Contains(first.stdout, "new, empty database") {
				t.Errorf("a script that reads stdout gets the line too:\n%s", first.stdout)
			}
			if strings.Contains(second.stderr, "new, empty database") {
				t.Errorf("the second command says it too:\n%s", second.stderr)
			}
		})
	}
}

type streams struct{ stdout, stderr string }

func runApart(t *testing.T, args ...string) streams {
	t.Helper()
	var stdout, stderr strings.Builder
	// The second token create fails, because the name is in use.
	Execute(t.Context(), args, strings.NewReader(""), &stdout, &stderr, "test")
	return streams{stdout.String(), stderr.String()}
}
