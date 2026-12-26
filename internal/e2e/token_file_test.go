package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/database/databasetest"
	"github.com/LeonBerner/tsune/internal/fleet"
	"github.com/LeonBerner/tsune/internal/identity"
	jobstore "github.com/LeonBerner/tsune/internal/jobs/store"
)

type sharedDatabase struct {
	db         *database.DB
	people     *identity.Store
	configPath string
}

func newSharedDatabase(t *testing.T) *sharedDatabase {
	t.Helper()
	address := databasetest.PostgresDatabase(t, databasetest.RequirePostgres(t))
	t.Setenv(config.DatabaseURLEnv, address)
	db, err := database.Open(address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	configPath := prepare(t, options{}).writeConfig(t, options{}, "127.0.0.1:0")
	return &sharedDatabase{db: db, people: identity.New(db, fleet.New(db, jobstore.New(db))), configPath: configPath}
}

func (s *sharedDatabase) run(t *testing.T, flags ...string) (served bool, log string) {
	t.Helper()
	return s.watch(t, exec.Command(filepath.Join(tsuneBin, "tsune"), append([]string{"--config", s.configPath, "start"}, flags...)...), nil)
}

func (s *sharedDatabase) runOnAFullDisk(t *testing.T, during func(process *os.Process), flags ...string) (served bool, log string) {
	t.Helper()
	command := append([]string{"-c", `ulimit -f 0 && exec "$@"`, "sh", filepath.Join(tsuneBin, "tsune"), "--config", s.configPath, "start"}, flags...)
	return s.watch(t, exec.Command("/bin/sh", command...), during)
}

func (s *sharedDatabase) watch(t *testing.T, command *exec.Cmd, during func(process *os.Process)) (served bool, log string) {
	t.Helper()
	output := &lockedBuffer{}
	command.Dir, command.Stdout, command.Stderr = filepath.Dir(s.configPath), output, output
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = command.Wait(); close(exited) }()
	defer func() { _ = command.Process.Kill(); <-exited }()
	if during != nil {
		during(command.Process)
	}
	ended := func() bool {
		select {
		case <-exited:
			return true
		default:
			return false
		}
	}
	eventually(t, "a server or the end of the start", func() bool { return ended() || strings.Contains(output.String(), "listening on") })
	served = strings.Contains(output.String(), "listening on")
	_ = command.Process.Signal(syscall.SIGTERM)
	eventually(t, "the end of the start", ended)
	if code := command.ProcessState.ExitCode(); (code == 0) != served {
		t.Errorf("code = %d, served = %t:\n%s", code, served, output)
	}
	if strings.Contains(output.String(), identity.TokenPrefix) {
		t.Errorf("the log shows a token:\n%s", output)
	}
	return served, output.String()
}

func (s *sharedDatabase) activeTokens(t *testing.T) (names []string) {
	t.Helper()
	tokens, err := s.people.ListTokens(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range tokens {
		if token.RevokedAt == nil {
			names = append(names, token.Name)
		}
	}
	return names
}

func (s *sharedDatabase) works(t *testing.T, path string) bool {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	known, err := s.people.Authenticate(t.Context(), strings.TrimSpace(string(body)))
	return err == nil && known.Role == identity.RoleOperator
}

func (s *sharedDatabase) atEachRevoke(t *testing.T, statement string) {
	t.Helper()
	for _, sql := range []string{
		"CREATE FUNCTION at_revoke() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN " + statement + "; RETURN NEW; END $$",
		"CREATE TRIGGER at_revoke BEFORE UPDATE ON tokens FOR EACH ROW EXECUTE FUNCTION at_revoke()",
	} {
		if _, err := s.db.Pool().ExecContext(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
}

func warningAbout(log, path string) string {
	for line := range strings.Lines(log) {
		if strings.Contains(line, "warning: ") && strings.Contains(line, path) {
			return line
		}
	}
	return ""
}

func TestATokenThatTsuneCannotWriteToItsFileDoesNotStayActive(t *testing.T) {
	t.Run("each try ends its own token", func(t *testing.T) {
		s, path := newSharedDatabase(t), filepath.Join(t.TempDir(), "commands.token")
		for try := range 2 {
			served, log := s.runOnAFullDisk(t, nil, "--commands-token-file", path)
			if served || !strings.Contains(log, path) {
				t.Errorf("served = %t, want no server without the file that the person asked for:\n%s", served, log)
			}
			if active := s.activeTokens(t); len(active) != 0 {
				t.Errorf("try %d left the tokens %q, which nobody can read", try+1, active)
			}
		}
		if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 0 {
			t.Errorf("the folder holds %v, err = %v; want nothing", entries, err)
		}
		if served, log := s.run(t, "--commands-token-file", path); !served || !s.works(t, path) {
			t.Errorf("no working token after the disk has space again:\n%s", log)
		}
	})
	t.Run("also when the start is stopped then", func(t *testing.T) {
		s, path := newSharedDatabase(t), filepath.Join(t.TempDir(), "commands.token")
		s.atEachRevoke(t, "PERFORM pg_sleep(1)")
		s.runOnAFullDisk(t, func(process *os.Process) {
			for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				var revokes int
				if err := s.db.Pool().QueryRowContext(t.Context(), "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event = 'PgSleep'").Scan(&revokes); err != nil {
					t.Fatal(err)
				}
				if revokes != 0 {
					_ = process.Signal(syscall.SIGTERM)
					return
				}
				if process.Signal(syscall.Signal(0)) != nil {
					break
				}
			}
			t.Error("start did not try to revoke the token that nobody can read")
		}, "--commands-token-file", path)
		if active := s.activeTokens(t); len(active) != 0 {
			t.Errorf("the stop left the tokens %q, which nobody can read", active)
		}
	})
	t.Run("and a revoke that fails names the token", func(t *testing.T) {
		s, path := newSharedDatabase(t), filepath.Join(t.TempDir(), "commands.token")
		s.atEachRevoke(t, "RAISE EXCEPTION 'no revoke now'")
		served, log := s.runOnAFullDisk(t, nil, "--commands-token-file", path)
		active := s.activeTokens(t)
		if served || len(active) != 1 {
			t.Fatalf("served = %t, tokens = %q; want no server and one token, or this test proves nothing:\n%s", served, active, log)
		}
		for _, want := range []string{path, "tsune token revoke " + active[0], "--config " + s.configPath} {
			if !strings.Contains(log, want) {
				t.Errorf("the error does not say %q, and a token stays active:\n%s", want, log)
			}
		}
	})
}

func TestATokenThatOtherUsersCouldReadIsRevokedBeforeItsFileGoes(t *testing.T) {
	s, path := newSharedDatabase(t), filepath.Join(t.TempDir(), "commands.token")
	s.run(t, "--commands-token-file", path)
	exposed := s.activeTokens(t)
	if len(exposed) != 1 {
		t.Fatalf("tokens = %q, want one", exposed)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}

	served, log := s.run(t, "--commands-token-file", path)

	warning := warningAbout(log, path)
	revoke, remove := strings.Index(warning, "tsune token revoke "+exposed[0]), strings.Index(warning, "delete")
	if !served || revoke < 0 || remove < revoke {
		t.Errorf("served = %t; want a server, and a warning that says to revoke %s and then to delete %s:\n%s", served, exposed[0], path, log)
	}
	if active := s.activeTokens(t); !slices.Equal(active, exposed) {
		t.Errorf("tokens = %q, want the same as before, %q", active, exposed)
	}
	if err := s.people.RevokeToken(t.Context(), exposed[0]); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if served, log := s.run(t, "--commands-token-file", path); !served || !s.works(t, path) || len(s.activeTokens(t)) != 1 {
		t.Errorf("the advice does not lead to one new token, tokens = %q:\n%s", s.activeTokens(t), log)
	}
}

func TestAServerRunsWithATokenFileThatNoLongerWorks(t *testing.T) {
	for name, spoil := range map[string]func(t *testing.T, s *sharedDatabase, path string){
		"somebody revoked the token": func(t *testing.T, s *sharedDatabase, _ string) {
			if err := s.people.RevokeToken(t.Context(), s.activeTokens(t)[0]); err != nil {
				t.Fatal(err)
			}
		},
		"the file is empty": func(t *testing.T, _ *sharedDatabase, path string) { writeFile(t, path, "", 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			s, path := newSharedDatabase(t), filepath.Join(t.TempDir(), "it's a folder", "commands.token")
			if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			s.run(t, "--commands-token-file", path)
			spoil(t, s, path)
			before, body := s.activeTokens(t), readFile(t, path)

			served, log := s.run(t, "--commands-token-file", path)

			if !served {
				t.Errorf("no server, and it works for each other client:\n%s", log)
			}
			if active := s.activeTokens(t); !slices.Equal(active, before) || readFile(t, path) != body {
				t.Errorf("tokens = %q, were %q; want no new token before the person asks for one", active, before)
			}
			if strings.Contains(log, `TSUNE_TOKEN="$(cat `) {
				t.Errorf("the log says to use a token that does not work:\n%s", log)
			}
			advice := regexp.MustCompile(`delete it, then run (tsune start .*?) again`).FindStringSubmatch(warningAbout(log, path))
			if advice == nil {
				t.Fatalf("no warning about %s says how to get a new token:\n%s", path, log)
			}
			words, err := exec.Command("/bin/sh", "-c", "for word in "+advice[1]+`; do printf '%s\n' "$word"; done`).Output()
			if want := []string{"tsune", "start", "--config", s.configPath, "--commands-token-file", path}; err != nil || !slices.Equal(strings.Split(strings.TrimSpace(string(words)), "\n"), want) {
				t.Errorf("the advice %q is the command %q, err = %v; want %q", advice[1], words, err, want)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if served, log := s.run(t, "--commands-token-file", path); !served || !s.works(t, path) {
				t.Errorf("the advice leads to no new token:\n%s", log)
			}
		})
	}
}

func TestTheHintAboutAnOperatorTokenKnowsTheTokenFile(t *testing.T) {
	const hint = "you have no operator token"
	s, path := newSharedDatabase(t), filepath.Join(t.TempDir(), "commands.token")
	if _, log := s.run(t); !strings.Contains(log, hint) {
		t.Errorf("no hint without a token:\n%s", log)
	}
	for _, start := range []string{"first", "second"} {
		if _, log := s.run(t, "--commands-token-file", path); strings.Contains(log, hint) || !strings.Contains(log, path) {
			t.Errorf("the %s start with the file says that there is no token:\n%s", start, log)
		}
	}
	if err := s.people.RevokeToken(t.Context(), s.activeTokens(t)[0]); err != nil {
		t.Fatal(err)
	}
	if _, log := s.run(t, "--commands-token-file", path); !strings.Contains(log, hint) {
		t.Errorf("no hint after somebody revoked the only token:\n%s", log)
	}
}

func TestStartWarnsAboutATokenFileInAFolderThatOtherUsersCanWrite(t *testing.T) {
	for name, test := range map[string]struct {
		mode  os.FileMode
		warns bool
	}{
		"each user can write":       {0o707, true},
		"the group can write":       {0o770, true},
		"others can only read it":   {0o755, false},
		"it is for the person only": {0o700, false},
	} {
		t.Run(name, func(t *testing.T) {
			s, folder := newSharedDatabase(t), filepath.Join(t.TempDir(), "tokens")
			if err := os.Mkdir(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(folder, test.mode); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(folder, "commands.token")
			served, log := s.run(t, "--commands-token-file", path)
			if !served || !s.works(t, path) {
				t.Errorf("served = %t, want a server and a token:\n%s", served, log)
			}
			if warned := strings.Contains(warningAbout(log, folder), "other users"); warned != test.warns {
				t.Errorf("start warns about the folder: %t, want %t:\n%s", warned, test.warns, log)
			}
			if info, err := os.Stat(folder); err != nil || info.Mode().Perm() != test.mode {
				t.Errorf("info = %v, err = %v; want the folder of the person as it was", info, err)
			}
		})
	}
}

func TestStartNeverSaysToDeleteAFileThatIsNotItsOwn(t *testing.T) {
	for name, mode := range map[string]os.FileMode{"for the person only": 0o600, "that others can read": 0o644} {
		t.Run(name, func(t *testing.T) {
			s := newSharedDatabase(t)
			path := filepath.Join(t.TempDir(), "notes.txt")
			const notes = "the notes of a person\nwith a second line\n"
			writeFile(t, path, notes, mode)
			served, log := s.run(t, "--commands-token-file", path)
			warning := warningAbout(log, path)
			if !served || !strings.Contains(warning, "another file") || strings.Contains(warning, "delete") || strings.Contains(warning, "revoke") {
				t.Errorf("served = %t; want a server, and a warning that says to name another file:\n%s", served, log)
			}
			if strings.Contains(log, "the notes of a person") || readFile(t, path) != notes || len(s.activeTokens(t)) != 0 {
				t.Errorf("start printed or changed the file, or made a token: %q\n%s", readFile(t, path), log)
			}
		})
	}
}

func TestAnEmptyNameOfTheTokenFileIsAnError(t *testing.T) {
	s := newSharedDatabase(t)
	for _, empty := range []string{"", " "} {
		if served, log := s.run(t, "--commands-token-file", empty); served || !strings.Contains(log, "--commands-token-file") || !strings.Contains(log, "empty") {
			t.Errorf("%q: served = %t, want an error that names the flag:\n%s", empty, served, log)
		}
	}
	if active := s.activeTokens(t); len(active) != 0 {
		t.Errorf("tokens = %q, want none", active)
	}
}

func TestTheTokenFileInTheStateFolderIsForTheCommandsOnThisMachine(t *testing.T) {
	t.Setenv("TSUNE_URL", "")
	t.Setenv("TSUNE_TOKEN", "")
	s := newSharedDatabase(t)
	path := filepath.Join(filepath.Dir(s.configPath), "state", "commands.token")
	for _, start := range []string{"first", "second"} {
		if served, log := s.run(t, "--commands-token-file", path); !served || !s.works(t, path) || len(s.activeTokens(t)) != 1 {
			t.Fatalf("the %s start: served = %t, tokens = %q; want a server and one token:\n%s", start, served, s.activeTokens(t), log)
		}
	}
	start := exec.Command(filepath.Join(tsuneBin, "tsune"), "--config", s.configPath, "start", "--commands-token-file", path)
	s.watch(t, start, func(*os.Process) {
		eventually(t, "a reload with no TSUNE_TOKEN", func() bool {
			return exec.Command(filepath.Join(tsuneBin, "tsune"), "--config", s.configPath, "reload").Run() == nil
		})
	})
	if info, err := os.Stat(filepath.Dir(path)); err != nil || info.Mode().Perm()&0o066 != 0 {
		t.Errorf("info = %v, err = %v; want a folder that nobody else can list or change", info, err)
	}
}

func TestATokenFileOfAnotherUserStopsNoServer(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read each file")
	}
	s, path := newSharedDatabase(t), filepath.Join(t.TempDir(), "commands.token")
	writeFile(t, path, "closed", 0o000)
	served, log := s.run(t, "--commands-token-file", path)
	if !served || !strings.Contains(warningAbout(log, path), "another file") || len(s.activeTokens(t)) != 0 {
		t.Errorf("served = %t, tokens = %q; want a server, a warning and no token:\n%s", served, s.activeTokens(t), log)
	}
}

func TestTheAdviceForANewTokenKeepsTheRole(t *testing.T) {
	s, path := newSharedDatabase(t), filepath.Join(t.TempDir(), "commands.token")
	writeFile(t, path, "", 0o600)
	if served, log := s.run(t, "--role=api", "--commands-token-file", path); !served || !strings.Contains(warningAbout(log, path), "--role api") {
		t.Errorf("served = %t; want a warning whose command starts the same part again:\n%s", served, log)
	}
}

func TestADatabaseThatFailsAtTheNewTokenNamesIt(t *testing.T) {
	s, path := newSharedDatabase(t), filepath.Join(t.TempDir(), "commands.token")
	for _, sql := range []string{
		"CREATE FUNCTION at_commit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no commit now'; END $$",
		"CREATE CONSTRAINT TRIGGER at_commit AFTER INSERT ON tokens DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION at_commit()",
	} {
		if _, err := s.db.Pool().ExecContext(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	served, log := s.run(t, "--commands-token-file", path)
	if served || !strings.Contains(log, "no commit now") || !regexp.MustCompile(`the token local-commands\S*: .*tsune token list`).MatchString(log) {
		t.Errorf("served = %t; want no server, and an error that names the token to look for:\n%s", served, log)
	}
	if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 0 {
		t.Errorf("the folder holds %v, err = %v; want nothing", entries, err)
	}
}
