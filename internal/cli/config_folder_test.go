package cli

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/LeonBerner/tsune/internal/fakegh"
)

func TestAFolderInTheConfigFlagIsRefusedBeforeAnyServerIsAsked(t *testing.T) {
	const server, runner = "config.yaml", "runner.yaml"
	for _, test := range []struct {
		command []string
		file    string
	}{
		{[]string{"start"}, server},
		{[]string{"reload"}, server},
		{[]string{"blame", "upload.go"}, server},
		{[]string{"eval", "start", "j_1"}, server},
		{[]string{"eval", "report", "9c1e"}, server},
		{[]string{"eval", "compare", "9c1e", "9c1f"}, server},
		{[]string{"setup", "show"}, server},
		{[]string{"setup", "check"}, server},
		{[]string{"token", "create", "me"}, server},
		{[]string{"token", "list"}, server},
		{[]string{"user", "list"}, server},
		{[]string{"invite", "list"}, server},
		{[]string{"admin", "export-events", "j_1"}, server},
		{[]string{"runner", "start"}, runner},
		{[]string{"runner", "check", "--repo", "owner/name"}, runner},
		{[]string{"kubernetes", "install"}, runner},
		{[]string{"init"}, ""},
	} {
		t.Run(strings.Join(test.command, " "), func(t *testing.T) {
			own := newMachine(t)
			fakegh.Install(t, "octo")
			clone := newBlamedClone(t)
			clone.commit("package upload")
			t.Chdir(clone.directory)
			parent := t.TempDir()
			plane := serveReload(t, nil)
			writeConfigFile(t, parent, "config.yaml", "")
			writeConfigFile(t, parent, "state/commands.token", "mch_parent\n")
			state := writeConfigFile(t, parent, "state/control-plane.json", "")
			writeState(t, state, plane.URL)
			lockFile(t, state, syscall.LOCK_EX)
			folder := filepath.Join(parent, "it's tsune")
			writeConfigFile(t, folder, "config.yaml", "")
			link := filepath.Join(parent, "link")
			if err := os.Symlink(folder, link); err != nil {
				t.Fatal(err)
			}
			before := contents(t, parent)

			for _, named := range []string{folder, folder + "/", link} {
				code, output := run(t, append([]string{"--config", named}, test.command...)...)

				want := "tsune init " + shellWord(filepath.Clean(named)) + "\n"
				if test.file != "" {
					want = "--config " + shellWord(filepath.Join(named, test.file)) + "\n"
				}
				if code == 0 || !strings.Contains(output, want) {
					t.Errorf("--config %s: code = %d, want a refusal with %q:\n%s", named, code, want, output)
				}
			}

			if calls := plane.seen(); len(calls) != 0 {
				t.Errorf("the server of the parent folder got %+v, want nothing", calls)
			}
			if after := contents(t, parent); !maps.Equal(before, after) {
				t.Errorf("the folders hold %q, want %q as before", slices.Sorted(maps.Keys(after)), slices.Sorted(maps.Keys(before)))
			}
			wantAbsent(t, own)
		})
	}
}

func TestReloadNeedsOnlyTheFolderOfTheFileThatConfigNames(t *testing.T) {
	newMachine(t)
	folder := t.TempDir()
	plane := serveReload(t, nil)
	writeConfigFile(t, folder, "state/commands.token", "mch_mine\n")
	state := writeConfigFile(t, folder, "state/control-plane.json", "")
	writeState(t, state, plane.URL)
	lockFile(t, state, syscall.LOCK_EX)

	mustRun(t, "reload", "--config", filepath.Join(folder, "config.yaml"))
}

func TestARunnerWithNoFolderSaysHowToNameAnother(t *testing.T) {
	folder := newMachine(t)
	fakegh.Install(t, "octo")
	hint := regexp.MustCompile(`runner\.yaml .*with --config`)

	if _, output := run(t, "runner", "start"); !hint.MatchString(output) {
		t.Errorf("the settings can be in another folder, and the output does not name --config:\n%s", output)
	}
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, output := run(t, "runner", "start"); hint.MatchString(output) {
		t.Errorf("the folder is there, and the output still sends the person to another one:\n%s", output)
	}
}

func TestTheWarningAboutGitIsNotInTheOutputOfInit(t *testing.T) {
	newMachine(t)
	folder := t.TempDir()
	writeConfigFile(t, folder, "runner.yaml", "token_file: runner.token\n")

	said := runApart(t, "init", folder)

	if !strings.Contains(said.stderr, "warning: runner.token") || strings.Contains(said.stdout, "warning") {
		t.Errorf("stderr = %q, stdout = %q; want the warning only on stderr", said.stderr, said.stdout)
	}
}

func TestTheCommandThatInitPrintsMakesTheTokenWhereTheRunnerReadsIt(t *testing.T) {
	elsewhere := filepath.Join(t.TempDir(), "my keys")
	for name, test := range map[string]struct{ named, tokenFile string }{
		"in the folder of the person":     {"", "state/runner.token"},
		"in a folder that init names":     {"it's my tsune", "state/runner.token"},
		"with a token beside the state":   {"it's my tsune", "keys/runner.token"},
		"with a token outside the folder": {"", filepath.Join(elsewhere, "runner.token")},
	} {
		t.Run(name, func(t *testing.T) {
			folder := newMachine(t)
			var arguments, flags []string
			if test.named != "" {
				folder = filepath.Join(t.TempDir(), test.named)
				arguments, flags = []string{folder}, []string{"--config", filepath.Join(folder, "config.yaml")}
			}
			writeConfigFile(t, folder, "runner.yaml", "token_file: "+test.tokenFile+"\n")
			tokenFile := test.tokenFile
			if !filepath.IsAbs(tokenFile) {
				tokenFile = filepath.Join(folder, tokenFile)
			}
			mustRun(t, append([]string{"init"}, arguments...)...)
			mustRun(t, append([]string{"token", "revoke", "local"}, flags...)...)
			removeFile(t, tokenFile)

			_, refusal := run(t, append([]string{"init"}, arguments...)...)
			printed := regexp.MustCompile(`\(umask 077; tsune token create .*\)`).FindString(refusal)
			executable, err := os.Executable()
			if err != nil || printed == "" {
				t.Fatalf("err = %v, no command in %q", err, refusal)
			}
			t.Chdir(t.TempDir())
			command := exec.CommandContext(t.Context(), "sh", "-c", `tsune() { "$TSUNE_BINARY" "$@"; }; `+printed)
			command.Env = append(os.Environ(), "TSUNE_BINARY="+executable, asTsuneEnv+"=1")
			if said, err := command.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v\n%s", printed, err, said)
			}

			// The command that made the file must have used the database of this folder.
			if tokens := mustRun(t, append([]string{"token", "list"}, flags...)...); !strings.Contains(tokens, "local-2") {
				t.Errorf("%s made its token in another database:\n%s", printed, tokens)
			}
			secret, err := os.ReadFile(tokenFile)
			if err != nil || !strings.HasPrefix(string(secret), "mch_") || strings.Count(string(secret), "\n") != 1 {
				t.Errorf("%s: the file that the runner reads holds %.4q, err = %v", printed, secret, err)
			}
			if again := mustRun(t, append([]string{"init"}, arguments...)...); !strings.Contains(again, "kept ") {
				t.Errorf("the next init does not take the token:\n%s", again)
			}
		})
	}
}

func TestInitLocksTheStateFolderAlsoForATokenElsewhere(t *testing.T) {
	folder := newMachine(t)
	writeConfigFile(t, folder, "runner.yaml", "token_file: keys/runner.token\n")
	mustRun(t, "init")
	tokenFile := filepath.Join(folder, "keys", "runner.token")
	removeFile(t, tokenFile)
	setLockWait(t)
	lockFile(t, filepath.Join(folder, "state"), syscall.LOCK_EX)

	code, output := run(t, "init")

	if code == 0 || !strings.Contains(output, "another program holds the lock") || !strings.Contains(output, "tsune init again") {
		t.Errorf("code = %d, output = %q, want it to name the lock and the next step", code, output)
	}
	wantAbsent(t, tokenFile)
}

func TestInitGoesOnWhereLocksDoNotWork(t *testing.T) {
	folder := newMachine(t)
	works := flock
	flock = func(*os.File, int) error { return syscall.ENOTSUP }
	t.Cleanup(func() { flock = works })

	said := runApart(t, "init")

	if !strings.Contains(said.stderr, "warning: ") || !strings.Contains(said.stderr, "lock") || strings.Contains(said.stdout, "warning") {
		t.Errorf("stderr = %q, stdout = %q; want a warning about the lock only on stderr", said.stderr, said.stdout)
	}
	if _, err := os.Stat(filepath.Join(folder, "state", "runner.token")); err != nil {
		t.Errorf("init stopped before the token: %v", err)
	}
}
