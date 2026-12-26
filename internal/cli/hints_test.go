package cli

import (
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/api/tsune/revision"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/fakegh"
)

const handleVariable = "TSUNE_GITHUB_HANDLE"

func hintedCommands(output, command string) []string {
	return regexp.MustCompile(regexp.QuoteMeta(command)+`\b[^;,\n]*`).FindAllString(output, -1)
}

func otherFolder(t *testing.T) (folder, configPath string) {
	t.Helper()
	newMachine(t)
	fakegh.Install(t, "octo")
	folder = filepath.Join(t.TempDir(), "a folder's name")
	return folder, writeConfigFile(t, folder, "config.yaml", "github:\n  handle: tsune-bot\n")
}

func TestEachCommandThatAHintNamesKeepsTheConfigOfTheCall(t *testing.T) {
	for name, test := range map[string]struct {
		prepare func(t *testing.T, folder string)
		args    []string
		names   []string
	}{
		"no account": {func(t *testing.T, folder string) {
			t.Setenv("GH_TOKEN", "")
			writeConfigFile(t, folder, "config.yaml", "")
		}, []string{"start"}, []string{"tsune start"}},
		"a factory that does not load": {func(t *testing.T, folder string) {
			writeConfigFile(t, folder, "factory/pipelines/default.yaml", "steps: [\n")
		}, []string{"start"}, []string{"tsune setup check"}},
		"the first start": {func(*testing.T, string) {}, []string{"start"}, []string{"tsune token create", "tsune reload"}},
		"a token file that is empty": {func(t *testing.T, folder string) {
			writeConfigFile(t, folder, "state/.gitignore", "*\n")
			writeConfigFile(t, folder, "state/commands.token", "")
		}, []string{"start"}, []string{"tsune start"}},
		"a lock of another program": {func(t *testing.T, folder string) {
			wait := stateLockWait
			stateLockWait = 100 * time.Millisecond
			t.Cleanup(func() { stateLockWait = wait })
			state := filepath.Dir(writeConfigFile(t, folder, "state/.gitignore", "*\n"))
			lockFile(t, state, syscall.LOCK_EX)
		}, []string{"start"}, []string{"tsune start"}},
		"no server": {func(*testing.T, string) {}, []string{"reload"}, []string{"tsune start"}},
		"a server and no token file": {func(t *testing.T, folder string) {
			path := writeConfigFile(t, folder, "state/control-plane.json", "")
			writeState(t, path, serveReload(t, nil).URL)
			lockFile(t, path, syscall.LOCK_EX)
		}, []string{"reload"}, []string{"tsune start"}},
		"a file that is not in effect": {func(*testing.T, string) {},
			[]string{"setup", "show", "agents/gone.md"}, []string{"tsune setup show"}},
		"a copy of a file that is not built in": {func(*testing.T, string) {},
			[]string{"setup", "eject", "agents/gone.md"}, []string{"tsune setup show"}},
		"a copy that is there already": {func(t *testing.T, folder string) {
			writeConfigFile(t, folder, "factory/agents/review.md", theirAgent)
		}, []string{"setup", "eject", "agents/review.md"}, []string{"tsune setup diff agents/review.md"}},
		"a token for nobody": {func(*testing.T, string) {},
			[]string{"token", "create", "reader", "--forge-read", "owner/repo", "--for", "ghost"}, []string{"tsune user list"}},
	} {
		t.Run(name, func(t *testing.T) {
			folder, configPath := otherFolder(t)
			test.prepare(t, folder)

			_, output := run(t, append(test.args, "--config", configPath)...)

			for _, command := range test.names {
				hints := hintedCommands(output, command)
				if len(hints) == 0 {
					t.Errorf("no hint names %s:\n%s", command, output)
				}
				for _, hint := range hints {
					if !strings.Contains(hint, configFlag(configPath)) {
						t.Errorf("the hint %q works on another configuration, want%s in it", hint, configFlag(configPath))
					}
				}
			}
		})
	}
}

func TestTheHintOfAnEvalKeepsTheConfigOfTheCall(t *testing.T) {
	folder, configPath := otherFolder(t)
	writeConfigFile(t, folder, "candidate/prompts/rules.md", "Our rules.\n")
	path, handler := tsunev1connect.NewEvalServiceHandler(&evalStarts{files: make(chan map[string]string, 1)})
	plane := serveAPI(t, atRevision(revision.Server()), path, handler)

	output := mustRun(t, "eval", "start", "--factory", filepath.Join(folder, "candidate"), "--url", plane.URL, "--token", "operator", "--config", configPath, "j_1")

	if hints := hintedCommands(output, "tsune eval report"); len(hints) != 1 || !strings.Contains(hints[0], configFlag(configPath)) {
		t.Errorf("the hints are %q, want one with%s", hints, configFlag(configPath))
	}
}

func TestARunnerNamesTheSettingsOfTheServerAndNotItsOwnForANewToken(t *testing.T) {
	for name, hasServer := range map[string]bool{"a server beside it": true, "no server beside it": false} {
		t.Run(name, func(t *testing.T) {
			folder, configPath := otherFolder(t)
			if !hasServer {
				removeFile(t, configPath)
			}
			runnerPath := writeConfigFile(t, folder, "runner.yaml", "control_plane: http://127.0.0.1:1\n")

			code, output := run(t, "runner", "start", "--config", runnerPath)

			hints := hintedCommands(output, "tsune token create")
			if code == 0 || len(hints) != 1 {
				t.Fatalf("code = %d, hints = %q; want a failure with one hint:\n%s", code, hints, output)
			}
			if strings.Contains(hints[0], configFlag(runnerPath)) {
				t.Errorf("the hint %q gives the settings of a runner to a command of the server", hints[0])
			}
			if strings.Contains(hints[0], configFlag(configPath)) != hasServer {
				t.Errorf("the hint is %q, want%s: %t", hints[0], configFlag(configPath), hasServer)
			}
		})
	}
}

func TestAHintOfSetupKeepsTheFolderOfTheCall(t *testing.T) {
	folder, configPath := otherFolder(t)
	candidate := filepath.Join(folder, "candidate")
	writeConfigFile(t, candidate, "agents/review.md", theirAgent)
	flags := " --dir " + shellWord(candidate) + configFlag(configPath)
	for command, args := range map[string][]string{
		"tsune setup diff agents/review.md": {"eject", "agents/review.md"},
		"tsune setup show":                  {"show", "agents/gone.md"},
	} {
		requireRefusal(t, 2, append(args, "--dir", candidate, "--config", configPath), command+flags)
	}
}

func linesAboutANewFolder(folder, output string) (lines []string) {
	for line := range strings.Lines(output) {
		if strings.Contains(line, folder) && strings.Contains(line, "--config") {
			lines = append(lines, line)
		}
	}
	return lines
}

func TestStartSaysOnceThatItMadeTheFolder(t *testing.T) {
	folder := newMachine(t)
	fakegh.Install(t, "octo")
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	setTrap(t, here, serveReload(t, nil))

	first, second := mustRun(t, "start"), mustRun(t, "start")

	said := linesAboutANewFolder(folder, first)
	if len(said) != 1 {
		t.Fatalf("start says %q, want one line that names %s and --config:\n%s", said, folder, first)
	}
	wantAll(t, said[0], "rename")
	if regexp.MustCompile(`(?i)\b(delete|remove)\b`).MatchString(said[0]) {
		t.Errorf("start tells a person to delete a folder that can hold jobs by the time that they read it: %s", said[0])
	}
	if strings.Index(first, said[0]) > strings.Index(first, "listening on") {
		t.Errorf("the line comes after the server listens:\n%s", first)
	}
	if strings.Contains(first, here) {
		t.Errorf("start looks at the folder in which the person stands:\n%s", first)
	}
	if again := linesAboutANewFolder(folder, second); len(again) != 0 {
		t.Errorf("the second start says %q, want nothing about a new folder", again)
	}
}

func TestStartSaysThatItMadeTheFolderAlsoWhenTheOldServerHoldsTheAddress(t *testing.T) {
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
	if said := linesAboutANewFolder(folder, output); len(said) != 1 {
		t.Errorf("start says %q, want one line that names %s and --config:\n%s", said, folder, output)
	}
}

func TestStartSaysNothingAboutAFolderThatItDidNotMake(t *testing.T) {
	for name, start := range map[string]func(t *testing.T, folder string) string{
		"a folder of the person": func(t *testing.T, folder string) string {
			if err := os.Mkdir(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			return mustRun(t, "start")
		},
		"a folder of init": func(t *testing.T, _ string) string {
			mustRun(t, "init")
			return mustRun(t, "start")
		},
		"a file that --config names": func(t *testing.T, folder string) string {
			defer wantAbsent(t, folder)
			return mustRun(t, "start", "--config", writeConfigFile(t, t.TempDir(), "config.yaml", ""))
		},
	} {
		t.Run(name, func(t *testing.T) {
			folder := newMachine(t)
			fakegh.Install(t, "octo")
			if said := linesAboutANewFolder(folder, start(t, folder)); len(said) != 0 {
				t.Errorf("start says %q, want nothing about a new folder", said)
			}
		})
	}
}

func TestAVariableNamesTheAccountOfAServerWithNoFileToChange(t *testing.T) {
	for name, test := range map[string]struct{ settings, token string }{
		"no token":             {"", ""},
		"a token":              {"", "fixture"},
		"a handle in the file": {"github:\n  handle: other\n", ""},
		"a GitHub App":         {"github:\n  app:\n    id: 12345\n    private_key_file: app.pem\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			folder := newMachine(t)
			github := fakegh.Install(t, "octo")
			t.Setenv("GH_TOKEN", test.token)
			t.Setenv(handleVariable, " tsune-bot ")
			writeTestRSAKey(t, folder, "app.pem")
			writeConfigFile(t, folder, "config.yaml", test.settings)

			server := startWith(t)
			if got := accountOf(t, server, folder); got != "tsune-bot" {
				t.Errorf("the account is %q, want tsune-bot", got)
			}
			mustRun(t, "reload")
			if got := accountOf(t, server, folder); got != "tsune-bot" {
				t.Errorf("after a reload the account is %q, want tsune-bot", got)
			}
			server.wait(t)
			if slices.Contains(github.Calls(), "api --hostname github.com --method GET user") {
				t.Error("start asks GitHub for an account that a person named")
			}
		})
	}
}

func TestAStartWithoutAnAccountNamesTheVariable(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, folder string, github *fakegh.GitHub){
		"no token":      func(t *testing.T, _ string, _ *fakegh.GitHub) { t.Setenv("GH_TOKEN", "") },
		"a wrong token": func(_ *testing.T, _ string, github *fakegh.GitHub) { github.Fail("gh: Bad credentials (HTTP 401)") },
		"a blank handle": func(t *testing.T, _ string, _ *fakegh.GitHub) {
			t.Setenv("GH_TOKEN", "")
			t.Setenv(handleVariable, " ")
		},
		"a GitHub App": func(t *testing.T, folder string, _ *fakegh.GitHub) {
			writeTestRSAKey(t, folder, "app.pem")
			writeConfigFile(t, folder, "config.yaml", "github:\n  app:\n    id: 12345\n    private_key_file: app.pem\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			folder := newMachine(t)
			prepare(t, folder, fakegh.Install(t, "octo"))
			code, output := run(t, "start")
			if code == 0 {
				t.Errorf("code = 0, want no server:\n%s", output)
			}
			wantAll(t, output, handleVariable)
		})
	}
}

func TestOnlyARefusedTokenIsATokenToCheck(t *testing.T) {
	for message, blames := range map[string]bool{
		"gh: Bad credentials (HTTP 401)":         true,
		"error connecting to api.github.com":     false,
		"gh: Service unavailable (HTTP 503)":     false,
		"gh: API rate limit exceeded (HTTP 403)": false,
	} {
		t.Run(message, func(t *testing.T) {
			newMachine(t)
			fakegh.Install(t, "octo").Fail(message)
			code, output := run(t, "start")
			if code == 0 {
				t.Errorf("code = 0, want no server:\n%s", output)
			}
			if got := strings.Contains(output, "check the token"); got != blames {
				t.Errorf("the output blames the token: %t, want %t:\n%s", got, blames, output)
			}
		})
	}
}

func TestStartWarnsAboutAFolderThatEveryUserCanChange(t *testing.T) {
	for mode, warns := range map[os.FileMode]bool{0o777: true, 0o775: true, 0o755: false, 0o700: false} {
		t.Run(mode.String(), func(t *testing.T) {
			folder := newMachine(t)
			fakegh.Install(t, "octo")
			if err := os.Mkdir(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			changeMode(t, folder, mode)
			warned := slices.ContainsFunc(slices.Collect(strings.Lines(mustRun(t, "start"))), func(line string) bool {
				return strings.Contains(line, "tsune: warning: ") && strings.Contains(line, folder+" ") && strings.Contains(line, "other users")
			})
			if warned != warns {
				t.Errorf("warned = %t, want %t", warned, warns)
			}
		})
	}
}

func TestEachStartPrintsTheAccountAndWhatNamesIt(t *testing.T) {
	const inFile = "github:\n  handle: tsune-bot\n"
	for name, test := range map[string]struct {
		variables map[string]string
		settings  string
		account   string
		source    string
	}{
		"the token in GH_TOKEN":             {nil, "", "octo", "GH_TOKEN"},
		"the token in GITHUB_TOKEN":         {map[string]string{"GH_TOKEN": "", "GITHUB_TOKEN": "fixture"}, "", "octo", "GITHUB_TOKEN"},
		"the file":                          {nil, inFile, "tsune-bot", "github.handle"},
		"the file with the login of an app": {nil, "github:\n  handle: \"tsune-bot[bot]\"\n", "tsune-bot[bot]", "github.handle"},
		"the file with no token":            {map[string]string{"GH_TOKEN": ""}, inFile, "tsune-bot", "github.handle"},
		"the variable":                      {map[string]string{handleVariable: "other"}, "", "other", handleVariable},
		"the variable over the file":        {map[string]string{handleVariable: "other"}, inFile, "other", handleVariable},
		"the file beside a GitHub App":      {nil, inFile + "  app:\n    id: 12345\n    private_key_file: app.pem\n", "tsune-bot", "github.handle"},
	} {
		t.Run(name, func(t *testing.T) {
			folder := newMachine(t)
			fakegh.Install(t, "octo")
			for variable, value := range test.variables {
				t.Setenv(variable, value)
			}
			writeTestRSAKey(t, folder, "app.pem")
			writeConfigFile(t, folder, "config.yaml", test.settings)

			for _, start := range []string{"first", "second"} {
				output := mustRun(t, "start")
				var said []string
				for line := range strings.Lines(output) {
					if strings.Contains(line, "works on GitHub as "+test.account) {
						said = append(said, line)
					}
				}
				if len(said) != 1 {
					t.Fatalf("the %s start says %q, want one line with the account %s:\n%s", start, said, test.account, output)
				}
				for _, source := range []string{"GH_TOKEN", "GITHUB_TOKEN", "github.handle", handleVariable} {
					if got := strings.Contains(said[0], source); got != (source == test.source) {
						t.Errorf("the %s start says %q, want %s as the only source", start, said[0], test.source)
					}
				}
			}
		})
	}
}

func TestAnAccountThatIsNoLoginStopsTheStart(t *testing.T) {
	for _, account := range []string{"octo cat", "octo/cat", "https://github.com/octo", "..", "octo?"} {
		for source, name := range map[string]func(t *testing.T, folder string){
			"github.handle": func(t *testing.T, folder string) {
				writeConfigFile(t, folder, "config.yaml", "github:\n  handle: \""+account+"\"\n")
			},
			handleVariable: func(t *testing.T, _ string) { t.Setenv(handleVariable, account) },
		} {
			t.Run(source+" is "+account, func(t *testing.T) {
				folder := newMachine(t)
				github := fakegh.Install(t, "octo")
				name(t, folder)

				code, output := run(t, "start")

				if code == 0 || strings.Contains(output, "listening on") {
					t.Errorf("code = %d, want no server, because commits would get this name:\n%s", code, output)
				}
				wantAll(t, output, source, account)
				if calls := github.Calls(); len(calls) != 0 {
					t.Errorf("gh got %q, want no call, because Tsune does not use the account of the token in its place", calls)
				}
				wantAbsent(t, filepath.Join(folder, "state"))
			})
		}
	}
}

func TestAReloadRefusesAnAccountThatIsNoLogin(t *testing.T) {
	folder := newMachine(t)
	fakegh.Install(t, "octo")
	writeConfigFile(t, folder, "config.yaml", "github:\n  handle: tsune-bot\n")
	server := startWith(t)
	writeConfigFile(t, folder, "config.yaml", "github:\n  handle: tsune bot\n")

	code, output := run(t, "reload")

	if code == 0 {
		t.Errorf("code = 0, want a refusal:\n%s", output)
	}
	wantAll(t, output, "github.handle", "tsune bot")
	if got := accountOf(t, server, folder); got != "tsune-bot" {
		t.Errorf("the account is %q, want tsune-bot as before", got)
	}
	server.wait(t)
}

func TestABlankTokenIsNotReplacedByTheOtherVariable(t *testing.T) {
	newMachine(t)
	github := fakegh.Install(t, "octo")
	t.Setenv("GH_TOKEN", " ")
	t.Setenv("GITHUB_TOKEN", "fixture")

	code, output := run(t, "start")

	if code == 0 || strings.Contains(output, "listening on") {
		t.Errorf("code = %d, want no server:\n%s", code, output)
	}
	wantAll(t, output, "GH_TOKEN")
	if calls := github.Calls(); len(calls) != 0 {
		t.Errorf("gh got %q, want no call, because gh would use the login that the person stored", calls)
	}
}

func TestSetupWithoutTheFolderOfTsuneSaysSo(t *testing.T) {
	for _, command := range []string{"show", "diff", "check"} {
		folder := newMachine(t)
		requireSetup(t, command)
		wantAbsent(t, folder)
	}
	folder := newMachine(t)
	exitCode, stdout, stderr := setup(t, "eject", "agents/review.md")
	if exitCode == 0 || stdout != "" {
		t.Errorf("eject exits %d, stdout = %q; want a refusal, because only start and init make the folder", exitCode, stdout)
	}
	wantAll(t, stderr, "there is no folder of Tsune at "+folder, "tsune init", "--config")
	for _, raw := range []string{"no such file or directory", "mkdir", "lstat"} {
		if strings.Contains(stderr, raw) {
			t.Errorf("eject prints the raw error %q: %s", raw, stderr)
		}
	}
	wantAbsent(t, folder)
}
