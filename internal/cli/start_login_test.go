package cli

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/terminaltest"
)

const sayYes = "tsune start --gh-login=yes"

var loginQuestion = regexp.MustCompile(`GitHub CLI[^\n]*\?`)

func logOf(server *runningStart) string {
	server.log.mu.Lock()
	defer server.log.mu.Unlock()
	return server.log.body.String()
}

func linesWith(text string, parts ...string) []string {
	return slices.DeleteFunc(strings.Split(text, "\n"), func(line string) bool {
		return slices.ContainsFunc(parts, func(part string) bool { return !strings.Contains(line, part) })
	})
}

type startAtTerminal struct {
	*terminaltest.Person
	stop context.CancelFunc
	done chan int
}

func sitAtTerminal(t *testing.T) *startAtTerminal {
	t.Helper()
	return &startAtTerminal{Person: terminaltest.Sit(t), done: make(chan int, 1)}
}

func startAt(t *testing.T, flags ...string) *startAtTerminal {
	t.Helper()
	s := sitAtTerminal(t)
	s.start(t, flags...)
	return s
}

func (s *startAtTerminal) start(t *testing.T, flags ...string) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	s.stop = cancel
	go func() {
		s.done <- Execute(ctx, append([]string{"start"}, flags...), s.Terminal, s.Terminal, s.Terminal, "test")
	}()
}

func (s *startAtTerminal) wantSoon(t *testing.T, what string, matches func(seen string) bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !matches(s.Seen()); time.Sleep(10 * time.Millisecond) {
		select {
		case code := <-s.done:
			if !matches(s.SeenAll(t)) {
				t.Fatalf("start ended with code %d before %s:\n%s", code, what, s.Seen())
			}
			s.done <- code
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("no sign of %s:\n%s", what, s.Seen())
		}
	}
}

func (s *startAtTerminal) wantQuestion(t *testing.T) {
	t.Helper()
	const what = "the question about the login of the GitHub CLI"
	s.wantSoon(t, what, func(seen string) bool {
		return loginQuestion.MatchString(seen) || strings.Contains(seen, "listening on")
	})
	if !loginQuestion.MatchString(s.Seen()) {
		t.Fatalf("start serves without %s:\n%s", what, s.Seen())
	}
}

func (s *startAtTerminal) wantServer(t *testing.T) (url string) {
	t.Helper()
	listening := regexp.MustCompile(`listening on (http://\S+)`)
	s.wantSoon(t, "the server", listening.MatchString)
	return listening.FindStringSubmatch(s.Seen())[1]
}

func (s *startAtTerminal) end(t *testing.T) (code int) {
	t.Helper()
	select {
	case code := <-s.done:
		s.SeenAll(t)
		return code
	case <-time.After(20 * time.Second):
		t.Fatalf("start did not end:\n%s", s.Seen())
		return -1
	}
}

func wantLoginNotKept(t *testing.T, folder, output string) {
	t.Helper()
	if strings.Contains(output, storedLogin) {
		t.Errorf("the output shows the token of the GitHub CLI:\n%s", output)
	}
	for name, body := range contents(t, folder) {
		if strings.Contains(body, storedLogin) {
			t.Errorf("%s keeps the token of the GitHub CLI", name)
		}
	}
}

func TestStartAsksOnceBeforeItUsesTheLoginOfTheGitHubCLI(t *testing.T) {
	folder, github := signedInMachine(t)
	first := startAt(t)
	first.wantQuestion(t)
	time.Sleep(200 * time.Millisecond)
	if calls := github.Calls(); len(calls) != 0 {
		t.Errorf("start called gh before the answer: %q", calls)
	}
	first.Type(t, "y\n")
	url := first.wantServer(t)
	if got := accountOf(t, &runningStart{url: url}, folder); got != "octo" {
		t.Errorf("the account is %q, want the one of the login", got)
	}
	first.stop()
	if code := first.end(t); code != 0 {
		t.Errorf("code = %d, want 0:\n%s", code, first.Seen())
	}
	if lines := linesWith(first.Seen(), "octo", "GitHub CLI"); len(lines) != 1 {
		t.Errorf("%d lines say that the account octo comes from the GitHub CLI, want 1:\n%s", len(lines), first.Seen())
	}
	if strings.Contains(first.Seen(), "neither github.app nor GH_TOKEN") {
		t.Errorf("start says that it has no token, after a yes:\n%s", first.Seen())
	}
	wantLoginNotKept(t, folder, first.Seen())
	if entries, err := os.ReadDir(folder); err != nil || len(entries) != 1 || entries[0].Name() != "state" {
		t.Errorf("the folder holds %v, err = %v; want only state, where no step can change the answer", entries, err)
	}

	second := startWith(t)
	if got := accountOf(t, second, folder); got != "octo" {
		t.Errorf("the account is %q at the second start, want the one of the login", got)
	}
	mustRun(t, "reload")
	if got := accountOf(t, second, folder); got != "octo" {
		t.Errorf("the account is %q after a reload, want the one of the login", got)
	}
	second.wait(t)
	third := startAt(t)
	third.wantServer(t)
	third.stop()
	third.end(t)
	for _, seen := range []string{logOf(second), third.Seen()} {
		if loginQuestion.MatchString(seen) {
			t.Errorf("start asks again after a yes:\n%s", seen)
		}
	}
}

func TestEachAnswerButYesIsANoThatAPersonCanChange(t *testing.T) {
	for name, answer := range map[string]string{"no": "n\n", "the Enter key alone": "\n", "another word": "maybe\n"} {
		t.Run(name, func(t *testing.T) {
			folder, github := signedInMachine(t)
			refused := func(s *startAtTerminal, when string) {
				t.Helper()
				if code := s.end(t); code == 0 || strings.Contains(s.Seen(), "listening on") {
					t.Errorf("%s: code = %d, want no server, because its account is unknown:\n%s", when, code, s.Seen())
				}
				wantAll(t, s.Seen(), sayYes, "GH_TOKEN")
				wantLoginUnused(t, github)
			}
			first := startAt(t)
			first.wantQuestion(t)
			first.Type(t, answer)
			refused(first, "after the answer")
			second := startAt(t)
			refused(second, "at the next start")
			if loginQuestion.MatchString(second.Seen()) {
				t.Errorf("start asks again after a no:\n%s", second.Seen())
			}

			startWith(t, "--gh-login=yes").wait(t)
			later := startWith(t)
			if got := accountOf(t, later, folder); got != "octo" {
				t.Errorf("the account is %q after a yes, want the one of the login", got)
			}
			later.wait(t)

			before := len(usesOfTheLogin(github))
			for _, args := range [][]string{{"start", "--gh-login=no"}, {"start"}} {
				if code, output := run(t, args...); code == 0 {
					t.Errorf("tsune %s: code = 0 after a no, output = %q", strings.Join(args, " "), output)
				}
			}
			if calls := usesOfTheLogin(github); len(calls) != before {
				t.Errorf("Tsune used the login after the person took the yes back: %q", calls[before:])
			}
		})
	}
}

func TestWhatAPersonTypedBeforeTheQuestionIsNoAnswer(t *testing.T) {
	for name, test := range map[string]struct {
		before, answer string
		yes            bool
	}{
		"a yes":              {"y\n", "n\n", false},
		"a no":               {"n\n", "y\n", true},
		"the Enter key":      {"\n", "y\n", true},
		"a pasted command":   {"tsune job list\n", "y\n", true},
		"the start of a yes": {"y", "\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			_, github := signedInMachine(t)
			s := sitAtTerminal(t)
			s.Type(t, test.before)
			s.wantSoon(t, "what the person typed", func(seen string) bool { return seen == test.before })
			s.start(t)
			s.wantQuestion(t)
			s.Type(t, test.answer)
			if test.yes {
				s.wantServer(t)
				s.stop()
				if code := s.end(t); code != 0 {
					t.Errorf("code = %d, want 0:\n%s", code, s.Seen())
				}
				return
			}
			s.wantSoon(t, "the end or a server", func(seen string) bool {
				return strings.Contains(seen, "listening on") || strings.Contains(seen, sayYes)
			})
			s.stop()
			if code := s.end(t); code == 0 || strings.Contains(s.Seen(), "listening on") {
				t.Errorf("code = %d, want no server after a no to the question:\n%s", code, s.Seen())
			}
			wantLoginUnused(t, github)
		})
	}
}

func TestTheQuestionSaysWhatAYesAllows(t *testing.T) {
	signedInMachine(t)
	s := startAt(t)
	s.wantQuestion(t)
	asked := s.Seen()
	s.stop()
	s.end(t)
	for what, words := range map[string]string{
		"why it asks":         `GH_TOKEN is not set`,
		"who gets the login":  `(?i)the control plane can [^.]*`,
		"that it can read":    `can [^.]*\bread\b`,
		"that it can comment": `can [^.]*\bcomment\b`,
		"that it can merge":   `can [^.]*\bmerge\b`,
		"in whose name":       `\bas you\b`,
		"that the login can do more than Tsune does": `(?i)login can often do more`,
		"that no agent gets it":                      `Agents do not get it`,
		"what a runner needs":                        `(?i)a runner needs its own GH_TOKEN`,
		"that it is for this folder":                 `for this folder\?`,
	} {
		if !regexp.MustCompile(words).MatchString(asked) {
			t.Errorf("the question does not say %s, %q:\n%s", what, words, asked)
		}
	}
	if regexp.MustCompile(`(?i)and its agents`).MatchString(asked) {
		t.Errorf("the question says that agents work with the login, and they never get it:\n%s", asked)
	}
}

func TestAServerWithTheLoginSaysThatARunnerNeedsATokenOfItsOwn(t *testing.T) {
	const command = "To let a runner and its steps use it too, start the runner with GH_TOKEN=$(gh auth token) tsune runner start"
	t.Run("in the folder of the person", func(t *testing.T) {
		signedInMachine(t)
		for _, flags := range [][]string{{"--gh-login=yes"}, nil} {
			server := startWith(t, flags...)
			server.wait(t)
			if lines := linesWith(logOf(server), command); len(lines) != 1 || strings.Contains(lines[0], "--config") {
				t.Errorf("start %q names the command for a runner in the lines %q, want one:\n%s", flags, lines, logOf(server))
			}
		}
	})
	t.Run("in another folder", func(t *testing.T) {
		signedInMachine(t)
		folder := t.TempDir()
		server := startWith(t, "--gh-login=yes", "--config", writeConfigFile(t, folder, "config.yaml", ""))
		server.wait(t)
		if want := command + configFlag(filepath.Join(folder, "runner.yaml")); len(linesWith(logOf(server), want)) != 1 {
			t.Errorf("no line names %q, the runner of this folder:\n%s", want, logOf(server))
		}
	})
	t.Run("not with a token that a runner can take too", func(t *testing.T) {
		signedInMachine(t)
		t.Setenv("GH_TOKEN", "exported")
		server := startWith(t, "--gh-login=yes")
		server.wait(t)
		if strings.Contains(logOf(server), command) {
			t.Errorf("start talks about the login, and it uses GH_TOKEN:\n%s", logOf(server))
		}
	})
}

func TestOnlyThePersonCanWriteTheKeptAnswer(t *testing.T) {
	before := syscall.Umask(0)
	t.Cleanup(func() { syscall.Umask(before) })
	folder, _ := signedInMachine(t)
	startWith(t, "--gh-login=yes").wait(t)
	for _, name := range []string{"state", "state/gh-login"} {
		if info, err := os.Stat(filepath.Join(folder, name)); err != nil || info.Mode().Perm()&0o022 != 0 {
			t.Errorf("%s: info = %v, err = %v; want nobody else to write it", name, info, err)
		}
	}
}

func TestAnAnswerThatAnotherUserCanWriteIsNoAnswer(t *testing.T) {
	for name, open := range map[string]struct {
		path string
		mode os.FileMode
	}{
		"a file that the group can write":   {"state/gh-login", 0o620},
		"a file that each user can write":   {"state/gh-login", 0o602},
		"a folder that the group can write": {"state", 0o770},
		"a folder that each user can write": {"state", 0o707},
	} {
		t.Run(name, func(t *testing.T) {
			folder, github := signedInMachine(t)
			startWith(t, "--gh-login=yes").wait(t)
			path := filepath.Join(folder, open.path)
			if err := os.Chmod(path, open.mode); err != nil {
				t.Fatal(err)
			}
			before := len(usesOfTheLogin(github))

			code, output := run(t, "start")
			if code == 0 {
				t.Errorf("code = 0, want no server on an answer that another user can give:\n%s", output)
			}
			wantAll(t, output, path, "other users", sayYes)
			asked := startAt(t)
			asked.wantQuestion(t)
			if calls := usesOfTheLogin(github); len(calls) != before {
				t.Errorf("Tsune used the login before a new answer: %q", calls[before:])
			}
			asked.Type(t, "y\n")
			asked.wantServer(t)
			asked.stop()
			asked.end(t)
			startWith(t).wait(t)
		})
	}
	for name, mode := range map[string]os.FileMode{"a file that others can only read": 0o644, "a file of the person alone": 0o600} {
		t.Run(name, func(t *testing.T) {
			folder, _ := signedInMachine(t)
			startWith(t, "--gh-login=yes").wait(t)
			if err := os.Chmod(filepath.Join(folder, "state/gh-login"), mode); err != nil {
				t.Fatal(err)
			}
			startWith(t).wait(t)
		})
	}
}

func TestAnAnswerInAnotherWordIsAskedAgain(t *testing.T) {
	folder, github := signedInMachine(t)
	startWith(t, "--gh-login=yes").wait(t)
	writeConfigFile(t, folder, "state/gh-login", "yes-to-something-else\n")
	before := len(usesOfTheLogin(github))
	s := startAt(t)
	s.wantQuestion(t)
	s.stop()
	s.end(t)
	if calls := usesOfTheLogin(github); len(calls) != before {
		t.Errorf("Tsune used the login on an answer to another question: %q", calls[before:])
	}
}

func TestSomethingElseInPlaceOfTheAnswerNamesTheWayOut(t *testing.T) {
	for name, put := range map[string]func(path string) error{
		"a link":   func(path string) error { return os.Symlink(filepath.Join(filepath.Dir(path), "elsewhere"), path) },
		"a folder": func(path string) error { return os.Mkdir(path, 0o700) },
	} {
		t.Run(name, func(t *testing.T) {
			folder, github := signedInMachine(t)
			writeConfigFile(t, folder, "state/.gitignore", "*\n")
			path := filepath.Join(folder, "state", "gh-login")
			if err := put(path); err != nil {
				t.Fatal(err)
			}
			code, output := run(t, "start")
			if code == 0 {
				t.Errorf("code = 0, want an error:\n%s", output)
			}
			wantAll(t, output, path, "delete it", sayYes)
			wantLoginUnused(t, github)
			if name == "a folder" {
				code, output := run(t, "start", "--gh-login=yes")
				if code == 0 {
					t.Errorf("code = 0, want an error, because the answer has no place:\n%s", output)
				}
				wantAll(t, output, path, "delete it")
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			startWith(t, "--gh-login=yes").wait(t)
		})
	}
}

func TestAStopAtTheQuestionSaysThatNoAnswerWasKept(t *testing.T) {
	signedInMachine(t)
	s := startAt(t)
	s.wantQuestion(t)
	s.stop()
	if code := s.end(t); code == 0 {
		t.Errorf("code = 0, want another one, because no server ran:\n%s", s.Seen())
	}
	if !regexp.MustCompile(`(?i)stopped, and no answer was kept`).MatchString(s.Seen()) || strings.Contains(s.Seen(), "context canceled") {
		t.Errorf("the screen does not say in plain words that no answer was kept:\n%s", s.Seen())
	}
}

func TestAPersonWhoGivesNoAnswerIsAskedAgain(t *testing.T) {
	for name, leave := range map[string]func(t *testing.T, s *startAtTerminal){
		"Ctrl+D": func(t *testing.T, s *startAtTerminal) { s.Type(t, "\x04") },
		"a stop": func(_ *testing.T, s *startAtTerminal) { s.stop() },
		"half a word": func(t *testing.T, s *startAtTerminal) {
			s.Type(t, "y")
			time.Sleep(50 * time.Millisecond)
			s.stop()
		},
	} {
		t.Run(name, func(t *testing.T) {
			folder, github := signedInMachine(t)
			first := startAt(t)
			first.wantQuestion(t)
			leave(t, first)
			first.end(t)
			if strings.Contains(first.Seen(), "listening on") {
				t.Errorf("start began to serve with no answer:\n%s", first.Seen())
			}
			wantLoginUnused(t, github)
			wantAbsent(t, filepath.Join(folder, "state"))
			second := startAt(t)
			second.wantQuestion(t)
			second.stop()
			second.end(t)
		})
	}
}

func TestStartAsksOnlyAPersonWhoSeesTheQuestionAndCanAnswer(t *testing.T) {
	for name, execute := range map[string]func(ctx context.Context, t *testing.T) (code int, output string){
		"no terminal": func(_ context.Context, t *testing.T) (int, string) { return run(t, "start") },
		"a yes that no person typed": func(ctx context.Context, t *testing.T) (int, string) {
			person := terminaltest.Sit(t)
			code := Execute(ctx, []string{"start"}, strings.NewReader("y\ny\n"), person.Terminal, person.Terminal, "test")
			return code, person.SeenAll(t)
		},
		"output that goes to a file": func(ctx context.Context, t *testing.T) (int, string) {
			person := terminaltest.Sit(t)
			person.Type(t, "y\ny\n")
			log := &cancelOnListen{cancel: func() {}}
			code := Execute(ctx, []string{"start"}, person.Terminal, log, log, "test")
			return code, log.body.String()
		},
	} {
		t.Run(name, func(t *testing.T) {
			folder, github := signedInMachine(t)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			code, output := execute(ctx, t)
			if code == 0 || ctx.Err() != nil || strings.Contains(output, "listening on") {
				t.Errorf("code = %d, err = %v, want start to end at once:\n%s", code, ctx.Err(), output)
			}
			if loginQuestion.MatchString(output) {
				t.Errorf("start asks where nobody answers:\n%s", output)
			}
			wantAll(t, output, sayYes, "GH_TOKEN", "github.handle", filepath.Join(folder, "config.yaml"))
			wantLoginUnused(t, github)
			wantAbsent(t, folder)
		})
	}
}

func TestTheAnswerIsForOneFolder(t *testing.T) {
	_, github := signedInMachine(t)
	startWith(t, "--gh-login=yes").wait(t)
	before := len(usesOfTheLogin(github))
	other := writeConfigFile(t, t.TempDir(), "config.yaml", "")
	code, output := run(t, "start", "--config", other)
	if code == 0 || len(usesOfTheLogin(github)) != before {
		t.Errorf("code = %d, calls %q; want no use of the login for another folder", code, usesOfTheLogin(github)[before:])
	}
	wantAll(t, output, sayYes+" --config "+other)
}

func TestStartDoesNotAskWhenItHasAnotherWayToGitHub(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, folder string){
		"GH_TOKEN":     func(t *testing.T, _ string) { t.Setenv("GH_TOKEN", "exported") },
		"GITHUB_TOKEN": func(t *testing.T, _ string) { t.Setenv("GITHUB_TOKEN", "exported") },
		"a GitHub App": func(t *testing.T, folder string) {
			writeTestRSAKey(t, folder, "app.pem")
			writeConfigFile(t, folder, "config.yaml", "github:\n  handle: tsune-bot\n  app:\n    id: 12345\n    private_key_file: app.pem\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			folder, github := signedInMachine(t)
			prepare(t, folder)
			s := startAt(t)
			s.wantServer(t)
			s.stop()
			if code := s.end(t); code != 0 || loginQuestion.MatchString(s.Seen()) {
				t.Errorf("code = %d, want a server and no question:\n%s", code, s.Seen())
			}
			if name == "GITHUB_TOKEN" {
				return
			}
			wantLoginUnused(t, github)
		})
	}
}

func TestTheSetupPageSaysThatARunnerDoesNotGetTheLogin(t *testing.T) {
	folder, _ := signedInMachine(t)
	server := startWith(t, "--gh-login=yes")
	client := tsunev1connect.NewSetupServiceClient(http.DefaultClient, server.url+"/api")
	request := connect.NewRequest(&tsunev1.GetSetupRequest{})
	request.Header().Set("Authorization", "Bearer "+readTokenFile(t, filepath.Join(folder, "config.yaml")))
	response, err := client.GetSetup(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	server.wait(t)
	checks := response.Msg.Setup.Checks
	if at := slices.IndexFunc(checks, func(check *tsunev1.SetupCheck) bool { return check.Name == "GitHub" }); at < 0 || !checks[at].Ok || !strings.Contains(checks[at].Detail, "GitHub CLI") || !strings.Contains(checks[at].Detail, "A runner needs GH_TOKEN") {
		t.Errorf("checks = %v, want GitHub to work, with the login for the control plane alone", checks)
	}
}

func TestAYesNeedsALoginOfTheGitHubCLI(t *testing.T) {
	t.Run("nobody is signed in", func(t *testing.T) {
		_, github := signedInMachine(t)
		github.RemoveStoredLogin()
		code, output := run(t, "start", "--gh-login=yes")
		if code == 0 {
			t.Errorf("code = 0, want no server, because its account is unknown:\n%s", output)
		}
		wantAll(t, output, "gh auth login")
	})
	t.Run("gh is not installed", func(t *testing.T) {
		signedInMachine(t)
		t.Setenv("PATH", t.TempDir())
		s := startAt(t)
		if code := s.end(t); code == 0 || loginQuestion.MatchString(s.Seen()) {
			t.Errorf("code = %d, want no server and no question about a program that is not there:\n%s", code, s.Seen())
		}
		wantAll(t, s.Seen(), "GH_TOKEN")
		if strings.Contains(s.Seen(), "--gh-login") {
			t.Errorf("the advice needs gh, which is not installed:\n%s", s.Seen())
		}
	})
	t.Run("another word than yes or no", func(t *testing.T) {
		_, github := signedInMachine(t)
		code := Execute(t.Context(), []string{"start", "--gh-login=always"}, strings.NewReader(""), io.Discard, io.Discard, "test")
		if code == 0 {
			t.Error("code = 0, want a refusal")
		}
		_, output := run(t, "start", "--gh-login=always")
		wantAll(t, output, "--gh-login", "yes", "no", "always")
		wantLoginUnused(t, github)
	})
}

func TestAStartInTheBackgroundOfAShellAsksNothing(t *testing.T) {
	_, github := signedInMachine(t)
	person := terminaltest.Sit(t)
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	shell := exec.CommandContext(ctx, "/bin/sh", "-c", `set -m; "$0" start & wait $!; echo "ended with $?"`, program)
	shell.Env = append(os.Environ(), asTsuneEnv+"=1")
	shell.Stdin, shell.Stdout, shell.Stderr = person.Terminal, person.Terminal, person.Terminal
	shell.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := shell.Run(); err != nil {
		t.Errorf("the shell: %v", err)
	}
	seen := person.SeenAll(t)
	if loginQuestion.MatchString(seen) || !strings.Contains(seen, sayYes) || !strings.Contains(seen, "ended with 2") {
		t.Errorf("a start in the background shows this, want the advice and no question:\n%s", seen)
	}
	if calls := usesOfTheLogin(github); len(calls) > 0 {
		t.Errorf("the start used the login: %q", calls)
	}
}
