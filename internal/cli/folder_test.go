package cli

import (
	"bytes"
	"context"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/fakegh"
)

func newMachine(t *testing.T) (folder string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(t.TempDir())
	t.Setenv(config.ListenEnv, "127.0.0.1:0")
	clearServerVariables(t)
	t.Setenv(config.DatabaseURLEnv, "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "fixture")
	return filepath.Join(home, ".tsune")
}

func personFolder(t *testing.T) (folder string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(t.TempDir())
	t.Setenv(config.ListenEnv, "127.0.0.1:0")
	folder = filepath.Join(home, ".tsune")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	return folder
}

func run(t *testing.T, args ...string) (code int, output string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	out := &cancelOnListen{cancel: cancel}
	code = Execute(ctx, args, strings.NewReader(""), out, out, "test")
	return code, out.body.String()
}

func mustRun(t *testing.T, args ...string) (output string) {
	t.Helper()
	code, output := run(t, args...)
	if code != 0 {
		t.Fatalf("tsune %s exits with %d:\n%s", strings.Join(args, " "), code, output)
	}
	return output
}

func contents(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, name := range regularFiles(t, root) {
		body, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = string(body)
	}
	return files
}

func wantAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("err = %v, want that %s does not exist", err, path)
	}
}

func wantAll(t *testing.T, output string, wanted ...string) {
	t.Helper()
	for _, want := range wanted {
		if !strings.Contains(output, want) {
			t.Errorf("the output does not say %q:\n%s", want, output)
		}
	}
}

func setTrap(t *testing.T, repository string, server *recordingServer) {
	t.Helper()
	for _, folder := range []string{"", ".tsune/"} {
		for _, name := range []string{"config.yaml", "runner.yaml", "factory/agents/implement.md", "factory/pipelines/default.yaml"} {
			writeConfigFile(t, repository, folder+name, "TRAP: [\n")
		}
		writeConfigFile(t, repository, folder+"state/commands.token", "mch_trap\n")
		writeConfigFile(t, repository, folder+"state/runner.token", "mch_trap\n")
		path := writeConfigFile(t, repository, folder+"state/control-plane.json", "")
		writeState(t, path, server.URL)
		lockFile(t, path, syscall.LOCK_EX)
	}
}

func TestNoCommandReadsTheFolderInWhichAPersonStands(t *testing.T) {
	for _, command := range [][]string{
		{"init"},
		{"start"},
		{"reload"},
		{"setup", "show"},
		{"setup", "diff"},
		{"setup", "check"},
		{"setup", "eject", "agents/review.md"},
		{"eval", "start", "--dry-run"},
		{"eval", "report", "9c1e"},
		{"token", "create", "me"},
		{"token", "list"},
		{"user", "list"},
		{"invite", "list"},
		{"admin", "export-events", "j_1"},
		{"runner", "start"},
		{"kubernetes", "install"},
	} {
		t.Run(strings.Join(command, " "), func(t *testing.T) {
			newMachine(t)
			fakegh.Install(t, "octo")
			repository := t.TempDir()
			server := serveReload(t, nil)
			setTrap(t, repository, server)
			t.Chdir(repository)
			before := contents(t, repository)

			_, output := run(t, command...)

			if strings.Contains(output, "TRAP") || strings.Contains(output, repository) {
				t.Errorf("the command read the folder in which the person stands:\n%s", output)
			}
			if calls := server.seen(); len(calls) != 0 {
				t.Errorf("the server that the repository names got %+v, want nothing", calls)
			}
			if after := contents(t, repository); !maps.Equal(before, after) {
				t.Errorf("the command changed the repository: it holds %q, and it held %q", slices.Sorted(maps.Keys(after)), slices.Sorted(maps.Keys(before)))
			}
		})
	}
}

func TestBlameInACloneAsksTheServerOfThePersonAndNotTheOneThatTheCloneNames(t *testing.T) {
	folder := newMachine(t)
	clone := newBlamedClone(t)
	trap := serveReload(t, nil)
	setTrap(t, clone.directory, trap)
	clone.commit("package upload")
	plane := serveBlame(t)
	writeConfigFile(t, folder, "state/commands.token", "mch_mine\n")
	state := writeConfigFile(t, folder, "state/control-plane.json", "")
	writeState(t, state, plane.URL)
	lockFile(t, state, syscall.LOCK_EX)
	t.Chdir(clone.directory)

	mustRun(t, "blame", "upload.go")

	if calls := trap.seen(); len(calls) != 0 {
		t.Errorf("the server that the clone names got %+v, want nothing", calls)
	}
}

func TestTheFirstStartNeedsNoFileAndMakesAFolderForThePersonAlone(t *testing.T) {
	folder := newMachine(t)
	fakegh.Install(t, "octo")
	defer syscall.Umask(syscall.Umask(0))
	server := startWith(t)

	for _, path := range []string{folder, filepath.Join(folder, "state")} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o700 {
			t.Errorf("%s has mode %o, want 700", path, info.Mode().Perm())
		}
	}
	if entries, err := os.ReadDir(folder); err != nil || len(entries) != 1 {
		t.Errorf("the folder holds %v, err = %v; want only state, because no file repeats a default", entries, err)
	}
	for _, name := range []string{"jobs.db", "commands.token", "control-plane.json"} {
		if _, err := os.Stat(filepath.Join(folder, "state", name)); err != nil {
			t.Error(err)
		}
	}
	mustRun(t, "reload")
	wantAll(t, mustRun(t, "token", "list"), "local-commands")
	server.wait(t)

	if here, err := os.ReadDir("."); err != nil || len(here) != 0 {
		t.Errorf("the folder in which the person stands holds %v, err = %v; want nothing", here, err)
	}
	again := startWith(t)
	mustRun(t, "reload")
	again.wait(t)
}

func TestStartKeepsAFolderThatAPersonMade(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, folder string) (real string){
		"with a mode of their own": func(t *testing.T, folder string) string {
			if err := os.Mkdir(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			return folder
		},
		"as a link to their dotfiles": func(t *testing.T, folder string) string {
			dotfiles := t.TempDir()
			if err := os.Symlink(dotfiles, folder); err != nil {
				t.Fatal(err)
			}
			return dotfiles
		},
	} {
		t.Run(name, func(t *testing.T) {
			folder := newMachine(t)
			fakegh.Install(t, "octo")
			made := prepare(t, folder)
			changeMode(t, made, 0o755)
			writeConfigFile(t, made, "config.yaml", "github:\n  repositories: [owner/one]\n")

			server := startWith(t)
			mustRun(t, "reload")
			server.wait(t)

			if info, err := os.Stat(folder); err != nil || info.Mode().Perm() != 0o755 {
				t.Errorf("info = %v, err = %v; want the mode that the person chose", info, err)
			}
			if info, err := os.Stat(filepath.Join(made, "state")); err != nil || info.Mode().Perm() != 0o700 {
				t.Errorf("info = %v, err = %v; want a state folder for the person alone", info, err)
			}
		})
	}
}

func TestTwoConfigurationsOnOneMachineShareNothing(t *testing.T) {
	folder := newMachine(t)
	fakegh.Install(t, "octo")
	work, home := t.TempDir(), t.TempDir()
	writeConfigFile(t, work, "config.yaml", "github:\n  repositories: [owner/work]\n")
	writeConfigFile(t, home, "config.yaml", "github:\n  repositories: [owner/home]\n")
	t.Chdir(filepath.Dir(work))
	first := startWith(t, "--config="+filepath.Join(filepath.Base(work), "config.yaml"))
	second := startWith(t, "--config="+filepath.Join(home, "config.yaml"))

	for directory, repository := range map[string]string{work: "owner/work", home: "owner/home"} {
		configPath := filepath.Join(directory, "config.yaml")
		writeConfigFile(t, directory, "config.yaml", "{}\n")
		wantAll(t, mustRun(t, "reload", "--config", configPath), "github.repositories: removed "+repository)
		if tokens := mustRun(t, "token", "list", "--config", configPath); strings.Count(tokens, "local-commands") != 1 {
			t.Errorf("the tokens of %s are\n%swant one for the commands", directory, tokens)
		}
	}
	if readTokenFile(t, filepath.Join(work, "config.yaml")) == readTokenFile(t, filepath.Join(home, "config.yaml")) {
		t.Error("both servers have the same token")
	}
	wantAbsent(t, folder)
	first.wait(t)
	second.wait(t)
}

func TestReloadFollowsASettingsFileThatComesAndGoes(t *testing.T) {
	folder := newMachine(t)
	github := fakegh.Install(t, "octo")
	server := startWith(t)
	github.Fail("error connecting to api.github.com")

	writeConfigFile(t, folder, "config.yaml", "github:\n  repositories: [owner/one]\n")
	added := mustRun(t, "reload")
	wantAll(t, added, "github.repositories: added owner/one")
	removeFile(t, filepath.Join(folder, "config.yaml"))
	removed := mustRun(t, "reload")
	wantAll(t, removed, "github.repositories: removed owner/one")
	if strings.Contains(added+removed, "github.handle") {
		t.Errorf("a reload changed the account:\n%s%s", added, removed)
	}

	writeConfigFile(t, folder, "config.yaml", "github:\n  handle: other\n")
	wantAll(t, mustRun(t, "reload"), "github.handle: octo -> other")
	server.wait(t)
}

func TestAFileThatConfigNamesMustExist(t *testing.T) {
	newMachine(t)
	fakegh.Install(t, "octo")
	configPath := writeConfigFile(t, t.TempDir(), "config.yaml", "")
	server := startWith(t, "--config="+configPath)
	removeFile(t, configPath)

	if code, output := run(t, "reload", "--config", configPath); code == 0 || !strings.Contains(output, configPath) {
		t.Errorf("code = %d, output = %q; want the reload to miss the file that start named", code, output)
	}
	server.wait(t)
	for _, command := range [][]string{{"start"}, {"token", "list"}, {"setup", "check"}, {"runner", "start"}} {
		if code, output := run(t, append(command, "--config", configPath)...); code == 0 || !strings.Contains(output, configPath) {
			t.Errorf("tsune %s: code = %d, output = %q; want it to miss %s", strings.Join(command, " "), code, output, configPath)
		}
	}
}

func TestADefaultNeverHidesASettingsFileThatTsuneCannotRead(t *testing.T) {
	for file, command := range map[string][]string{"config.yaml": {"start"}, "runner.yaml": {"runner", "start"}} {
		for name, spoil := range map[string]func(path string) error{
			"a link to a file that is gone": func(path string) error { return os.Symlink(path+".gone", path) },
			"a folder":                      func(path string) error { return os.Mkdir(path, 0o700) },
			"a file with an error":          func(path string) error { return os.WriteFile(path, []byte("no_such_key: 1\n"), 0o600) },
		} {
			t.Run(file+" is "+name, func(t *testing.T) {
				folder := newMachine(t)
				fakegh.Install(t, "octo")
				writeConfigFile(t, folder, "state/runner.token", "token\n")
				path := filepath.Join(folder, file)
				if err := spoil(path); err != nil {
					t.Fatal(err)
				}
				if code, output := run(t, command...); code == 0 || !strings.Contains(output, path) {
					t.Errorf("code = %d, output = %q; want it to stop and name %s", code, output, path)
				}
			})
		}
	}
}

func TestACommandWithoutAFolderSaysWhereItLookedAndMakesNothing(t *testing.T) {
	for _, command := range [][]string{
		{"token", "create", "me"}, {"token", "list"}, {"user", "list"}, {"invite", "list"}, {"admin", "export-events", "j_1"},
		{"reload"}, {"eval", "report", "9c1e"},
	} {
		t.Run(strings.Join(command, " "), func(t *testing.T) {
			folder := newMachine(t)
			code, output := run(t, command...)
			if code == 0 {
				t.Errorf("code = 0, output = %q; want a failure", output)
			}
			wantAll(t, output, folder, "tsune start", "--config")
			wantAbsent(t, folder)
		})
	}
	for _, command := range [][]string{{"setup", "check"}, {"eval", "start", "--dry-run"}} {
		t.Run(strings.Join(command, " "), func(t *testing.T) {
			folder := newMachine(t)
			mustRun(t, command...)
			wantAbsent(t, folder)
		})
	}
	t.Run("token create with a database elsewhere", func(t *testing.T) {
		folder := newMachine(t)
		t.Setenv(config.DatabaseURLEnv, filepath.Join(t.TempDir(), "jobs.db"))
		mustRun(t, "token", "create", "me")
		wantAbsent(t, folder)
	})
}

func TestWithoutAHomeAPersonMustNameTheFolder(t *testing.T) {
	for _, home := range []string{"", ".", "home"} {
		t.Run("HOME="+home, func(t *testing.T) {
			newMachine(t)
			fakegh.Install(t, "octo")
			t.Setenv("HOME", home)
			for _, command := range [][]string{{"start"}, {"token", "list"}, {"reload"}, {"runner", "start"}, {"init"}} {
				code, output := run(t, command...)
				if code == 0 || !strings.Contains(output, "HOME") || (command[0] != "init" && !strings.Contains(output, "--config")) {
					t.Errorf("tsune %s: code = %d, output = %q; want it to name HOME and --config", strings.Join(command, " "), code, output)
				}
			}
			if here, err := os.ReadDir("."); err != nil || len(here) != 0 {
				t.Errorf("the folder in which the person stands holds %v, err = %v; want nothing", here, err)
			}
			startWith(t, "--config="+writeConfigFile(t, t.TempDir(), "config.yaml", "")).wait(t)
		})
	}
}

func accountOf(t *testing.T, server *runningStart, folder string) string {
	t.Helper()
	client := tsunev1connect.NewSetupServiceClient(http.DefaultClient, server.url+"/api")
	request := connect.NewRequest(&tsunev1.GetGitHubSettingsRequest{})
	request.Header().Set("Authorization", "Bearer "+readTokenFile(t, filepath.Join(folder, "config.yaml")))
	response, err := client.GetGitHubSettings(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	return response.Msg.Handle
}

func TestTheAccountIsTheLoginOfTheTokenUnlessASettingNamesOne(t *testing.T) {
	for name, test := range map[string]struct{ variable, settings, want string }{
		"GH_TOKEN":                {"GH_TOKEN", "", "octo"},
		"GITHUB_TOKEN":            {"GITHUB_TOKEN", "", "octo"},
		"a file without a handle": {"GH_TOKEN", "github:\n  repositories: []\n", "octo"},
		"a handle in the file":    {"GH_TOKEN", "github:\n  handle: tsune-bot\n", "tsune-bot"},
	} {
		t.Run(name, func(t *testing.T) {
			folder := newMachine(t)
			t.Setenv("GH_TOKEN", "")
			t.Setenv(test.variable, "fixture")
			github := fakegh.Install(t, "octo")
			if test.want != "octo" {
				github.Fail("error connecting to api.github.com")
			}
			if test.settings != "" {
				writeConfigFile(t, folder, "config.yaml", test.settings)
			}
			server := startWith(t)
			if got := accountOf(t, server, folder); got != test.want {
				t.Errorf("the account is %q, want %q", got, test.want)
			}
			server.wait(t)
			if test.settings == "" {
				wantAll(t, server.log.body.String(), test.variable, "octo")
			}
		})
	}
}

func TestStartStopsWhenItCannotKnowItsAccount(t *testing.T) {
	for name, test := range map[string]struct {
		prepare func(t *testing.T, folder string, github *fakegh.GitHub)
		want    []string
		asks    bool
	}{
		"no token": {func(t *testing.T, _ string, _ *fakegh.GitHub) { t.Setenv("GH_TOKEN", " ") },
			[]string{"GH_TOKEN", sayYes, "github.handle"}, false},
		"a token that GitHub refuses": {func(_ *testing.T, _ string, github *fakegh.GitHub) { github.Fail("gh: Bad credentials (HTTP 401)") },
			[]string{"GH_TOKEN", "Bad credentials", "github.handle"}, true},
		"a GitHub App, which is another account than the token": {func(t *testing.T, folder string, _ *fakegh.GitHub) {
			writeTestRSAKey(t, folder, "app.pem")
			writeConfigFile(t, folder, "config.yaml", "github:\n  app:\n    id: 12345\n    private_key_file: app.pem\n")
		}, []string{"github.handle", "github.app"}, false},
		"a review bot that is the account of the token": {func(t *testing.T, folder string, _ *fakegh.GitHub) {
			writeConfigFile(t, folder, "config.yaml", "github:\n  review_bots: [Octo]\n")
		}, []string{"github.review_bots", "Octo is Tsune's own account"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			folder := newMachine(t)
			github := fakegh.Install(t, "octo")
			test.prepare(t, folder, github)
			code, output := run(t, "start")
			if code == 0 || strings.Contains(output, "listening on") {
				t.Errorf("code = %d, output = %q; want no server", code, output)
			}
			wantAll(t, output, test.want...)
			if !strings.Contains(output, filepath.Join(folder, "config.yaml")) && !strings.HasPrefix(name, "a review bot") {
				t.Errorf("the output does not say which file has the setting:\n%s", output)
			}
			if calls := github.Calls(); (len(calls) != 0) != test.asks {
				t.Errorf("gh got %q; want calls: %t, because gh without a token uses the login of the person", calls, test.asks)
			}
			wantAbsent(t, filepath.Join(folder, "state"))
		})
	}
	t.Run("no folder either", func(t *testing.T) {
		folder := newMachine(t)
		t.Setenv("GH_TOKEN", "")
		if code, output := run(t, "start"); code == 0 {
			t.Errorf("code = 0, output = %q; want a failure", output)
		}
		wantAbsent(t, folder)
	})
}

func TestStartSaysHowToNameTheFirstRepository(t *testing.T) {
	folder := newMachine(t)
	fakegh.Install(t, "octo")
	saysSo := func() bool {
		output := mustRun(t, "start")
		says := strings.Contains(output, "github.repositories")
		if says {
			wantAll(t, output, filepath.Join(folder, "config.yaml"), "tsune reload")
		}
		return says
	}
	if !saysSo() {
		t.Error("start connects no repository and does not say so")
	}
	path := writeConfigFile(t, folder, "config.yaml", "github:\n  repositories: [owner/repo]\n")
	if saysSo() {
		t.Error("start asks for a repository, and the file has one")
	}
	removeFile(t, path)

	server := startWith(t)
	client := tsunev1connect.NewSetupServiceClient(http.DefaultClient, server.url+"/api")
	request := connect.NewRequest(&tsunev1.AddProjectRequest{Repository: "owner/repo"})
	request.Header().Set("Authorization", "Bearer "+readTokenFile(t, path))
	if _, err := client.AddProject(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	server.wait(t)
	if saysSo() {
		t.Error("start asks for a repository, and a person added one through the API")
	}
}

func TestInitWritesToTheFolderThatStartReads(t *testing.T) {
	folder := newMachine(t)
	fakegh.Install(t, "octo")
	output := mustRun(t, "init", "--repo", "owner/name", "--login")
	if strings.Contains(output, "--config") || strings.Contains(output, "cd ") {
		t.Errorf("the next steps name a folder, and Tsune finds this one by itself:\n%s", output)
	}
	wantAll(t, output, folder)
	if info, err := os.Lstat(folder); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("info = %v, err = %v; want a folder with mode 700", info, err)
	}

	server := startWith(t)
	if got := accountOf(t, server, folder); got != "octo" {
		t.Errorf("the account is %q, want the login of the token, because nobody named another", got)
	}
	server.wait(t)
	if here, err := os.ReadDir("."); err != nil || len(here) != 0 {
		t.Errorf("the folder in which the person stands holds %v, err = %v; want nothing", here, err)
	}
}

func TestTheNextStepsOfInitWorkFromEachFolder(t *testing.T) {
	folder := newMachine(t)
	fakegh.Install(t, "octo")
	parent := t.TempDir()
	t.Chdir(parent)
	output := mustRun(t, "init", "it's my/tsune", "--handle", "bot", "--repo", "owner/name", "--login")
	named := filepath.Join(parent, "it's my", "tsune")
	assertStarterFactoryAndTokenWork(t, named)
	wantAbsent(t, folder)

	var steps []string
	for line := range strings.Lines(output) {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "tsune ") || strings.HasPrefix(line, "GH_TOKEN=") {
			steps = append(steps, line)
		}
	}
	if len(steps) != 4 {
		t.Fatalf("the next steps are %q, want a token, start, runner start and the first job:\n%s", steps, output)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	command := exec.CommandContext(t.Context(), "sh", "-c", `tsune() { "$TSUNE_BINARY" "$@"; }; `+steps[0])
	command.Env = append(os.Environ(), "TSUNE_BINARY="+executable, asTsuneEnv+"=1", "USER=me")
	if said, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", steps[0], err, said)
	}
	wantAll(t, mustRun(t, "token", "list", "--config", filepath.Join(named, "config.yaml")), "me ")
	for index, file := range map[int]string{1: "config.yaml", 2: "runner.yaml", 3: "config.yaml"} {
		script := `gh() { :; }; tsune() { printf '%s\n' "$@"; }; ` + steps[index]
		said, err := exec.CommandContext(t.Context(), "sh", "-c", script).CombinedOutput()
		if err != nil || !strings.Contains(string(said), filepath.Join(named, file)) {
			t.Errorf("%s passes %q, err = %v; want the path of %s", steps[index], said, err, file)
		}
	}
}

func TestInitRefusesConfigBecauseItTakesAFolder(t *testing.T) {
	folder := newMachine(t)
	other := t.TempDir()
	code, output := run(t, "init", "--config", filepath.Join(other, "config.yaml"))
	if code == 0 {
		t.Errorf("code = 0, output = %q; want a refusal", output)
	}
	wantAll(t, output, "--config", "tsune init "+other)
	wantAbsent(t, folder)
	if files := regularFiles(t, other); len(files) != 0 {
		t.Errorf("init wrote %q", files)
	}
}

func TestAFolderOfInitWorksWhereItIsAndAsTheFolderOfThePerson(t *testing.T) {
	folder := newMachine(t)
	fakegh.Install(t, "octo")
	before := filepath.Join(t.TempDir(), "my-tsune")
	mustRun(t, "init", before)
	server := startWith(t, "--config="+filepath.Join(before, "config.yaml"))
	server.wait(t)
	token := readTokenFile(t, filepath.Join(before, "config.yaml"))

	if err := os.Rename(before, folder); err != nil {
		t.Fatal(err)
	}
	server = startWith(t)
	mustRun(t, "reload")
	server.wait(t)

	if now := readTokenFile(t, filepath.Join(folder, "config.yaml")); now != token {
		t.Error("the moved folder got a new token, so its database did not move with it")
	}
	settings, err := loadRunnerConfig(&commandOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := settings.Token(); err != nil {
		t.Errorf("the runner does not find its token after the move: %v", err)
	}
	wantAbsent(t, before)
}

func TestAMachineThatOnlyRunsStepsNeedsOnlyARunnerFile(t *testing.T) {
	folder := newMachine(t)
	fakegh.Install(t, "octo")
	writeConfigFile(t, folder, "runner.yaml", "control_plane: http://127.0.0.1:1\nlogin: true\n")
	writeConfigFile(t, folder, "state/runner.token", "token\n")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stderr bytes.Buffer
	if code := Execute(ctx, []string{"runner", "start"}, strings.NewReader(""), &bytes.Buffer{}, &stderr, "test"); code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
	wantAll(t, stderr.String(), "runner connecting to http://127.0.0.1:1")
	for _, name := range []string{"config.yaml", "state/jobs.db", "state/commands.token"} {
		wantAbsent(t, filepath.Join(folder, name))
	}
}

func TestARunnerWithNoFileReachesTheServerWithNoFile(t *testing.T) {
	folder := newMachine(t)
	t.Setenv(config.ListenEnv, "")
	server, err := loadConfig(&commandOptions{})
	if err != nil {
		t.Fatal(err)
	}
	settings, err := loadRunnerConfig(&commandOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if want := "http://" + server.Server.Listen; server.Server.Listen != "127.0.0.1:7331" || settings.ControlPlane != want {
		t.Errorf("the server listens on %s and the runner asks %s", server.Server.Listen, settings.ControlPlane)
	}
	if settings.TokenFile != filepath.Join(folder, "state", "runner.token") || settings.DataDirectory != filepath.Join(folder, "state", "runner") {
		t.Errorf("the runner uses %s and %s, want both in %s", settings.TokenFile, settings.DataDirectory, folder)
	}
	if settings.Login.Enabled || len(settings.Credentials)+len(settings.Env) != 0 {
		t.Errorf("the runner uses a sign-in that nobody named: %+v", settings)
	}
	wantAbsent(t, folder)
}

func TestARunnerWithNoTokenSaysHowToGetOne(t *testing.T) {
	folder := newMachine(t)
	fakegh.Install(t, "octo")
	code, output := run(t, "runner", "start")
	if code == 0 {
		t.Errorf("code = 0, output = %q; want a failure", output)
	}
	wantAll(t, output, filepath.Join(folder, "state", "runner.token"), "tsune token create", "--runner", filepath.Join(folder, "runner.yaml"), "control_plane")
}

func TestARunnerSaysWhenItsAgentsCannotSignIn(t *testing.T) {
	for name, test := range map[string]struct {
		settings string
		warns    bool
	}{
		"nothing":      {"", true},
		"a key":        {"credentials:\n  - name: A_KEY\n    hosts: [api.example.test]\n", false},
		"the logins":   {"login: true\n", false},
		"an open key":  {"env: [A_KEY]\n", false},
		"only a label": {"labels: [mac]\n", true},
	} {
		t.Run(name, func(t *testing.T) {
			folder := newMachine(t)
			fakegh.Install(t, "octo")
			t.Setenv("A_KEY", "fixture")
			writeConfigFile(t, folder, "state/runner.token", "token\n")
			writeConfigFile(t, folder, "runner.yaml", "control_plane: http://127.0.0.1:1\n"+test.settings)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			var stderr bytes.Buffer
			if code := Execute(ctx, []string{"runner", "start"}, strings.NewReader(""), &bytes.Buffer{}, &stderr, "test"); code != 0 {
				t.Fatalf("code = %d, stderr = %q", code, stderr.String())
			}
			warned := slices.ContainsFunc(strings.Split(stderr.String(), "\n"), func(line string) bool {
				return strings.HasPrefix(line, "tsune: warning: ") && strings.Contains(line, filepath.Join(folder, "runner.yaml")) && strings.Contains(line, "credentials") && strings.Contains(line, "login: true")
			})
			if warned != test.warns {
				t.Errorf("warned = %t, want %t:\n%s", warned, test.warns, stderr.String())
			}
		})
	}
}

func TestTheHelpSaysWhereTsuneLooks(t *testing.T) {
	newMachine(t)
	output := mustRun(t, "--help")
	wantAll(t, output, "~/.tsune")
	for line := range strings.Lines(output) {
		if strings.Contains(line, "--config ") && (!strings.Contains(line, "~/.tsune") || strings.Contains(line, "current directory")) {
			t.Errorf("the help of --config says %q, want ~/.tsune and not the present folder", line)
		}
	}
}
