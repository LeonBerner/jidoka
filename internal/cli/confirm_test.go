package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/terminaltest"
)

type answers struct {
	typed         string
	stdin, stderr bool
	early         string
}

func runWithTerminal(t *testing.T, terminalFor answers, args ...string) (got commandRun, seen string) {
	t.Helper()
	person := terminaltest.Sit(t)
	if terminalFor.early != "" {
		person.Type(t, terminalFor.early)
		waitFor(t, "the early line", func() bool { return strings.Contains(person.Seen(), terminalFor.early) })
	}
	var stdout, piped bytes.Buffer
	stdin, stderr := io.Reader(strings.NewReader("y\n")), io.Writer(&piped)
	if terminalFor.stdin {
		stdin = person.Terminal
	}
	if terminalFor.stderr {
		stderr = person.Terminal
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	ended := make(chan int, 1)
	go func() { ended <- Execute(ctx, args, stdin, &stdout, stderr, "test") }()
	asked := false
	for {
		select {
		case code := <-ended:
			return commandRun{code, stdout.String(), piped.String()}, person.SeenAll(t)
		case <-time.After(5 * time.Millisecond):
			if !asked && strings.Contains(person.Seen(), "[y/N]") {
				asked = true
				person.Type(t, terminalFor.typed)
			}
		}
	}
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%s did not come", what)
		}
	}
}

func removals(server *recordingServer) int {
	return callsOf(server, tsunev1connect.SetupServiceRemoveProjectProcedure)
}

func removePlane(t *testing.T) *recordingServer {
	t.Helper()
	projects := []*tsunev1.Project{
		{Repository: "Acme/Shop", Source: tsunev1.ProjectSource_PROJECT_SOURCE_APP},
		{Repository: "acme/listed", Source: tsunev1.ProjectSource_PROJECT_SOURCE_CONFIG},
	}
	return serveAnswers(t, answersOfSetup(&tsunev1.Setup{Projects: projects}), refuseWith(connect.CodeUnimplemented, "no such method"))
}

func removeArgs(url string, more ...string) []string {
	return append([]string{"project", "remove", "acme/shop", "--url", url, "--token", secretToken}, more...)
}

func TestRemoveAsksAndOnlyAYesRemoves(t *testing.T) {
	const ctrlD = "\x04"
	for typed, removes := range map[string]bool{"y\n": true, "yes\n": true, "Y\n": true, "n\n": false, "\n": false, "yep\n": false, "acme/shop\n": false, ctrlD: false, "y" + ctrlD + ctrlD: false} {
		t.Run(fmt.Sprintf("%q", typed), func(t *testing.T) {
			server := removePlane(t)
			got, seen := runWithTerminal(t, answers{typed: typed, stdin: true, stderr: true}, removeArgs(server.URL)...)
			requireSays(t, seen, "Disconnect acme/shop", "settings", "[y/N]")
			if want := map[bool]int{true: 0, false: 4}[removes]; got.code != want || (removals(server) == 1) != removes {
				t.Errorf("exit code = %d and %d removals, want %d; the terminal shows:\n%s", got.code, removals(server), want, seen)
			}
			if !removes && got.stdout != "" {
				t.Errorf("stdout = %q, want nothing", got.stdout)
			}
		})
	}
}

func TestRemoveDoesNotAskAboutWhatItCannotRemove(t *testing.T) {
	for repository, want := range map[string]struct {
		code int
		says string
	}{"acme/gone": {3, "acme/gone is not connected"}, "acme/listed": {4, "config.yaml"}} {
		server := removePlane(t)
		got, seen := runWithTerminal(t, answers{typed: "y\n", stdin: true, stderr: true}, "project", "remove", repository, "--url", server.URL, "--token", secretToken)
		requireSays(t, seen, want.says)
		if got.code != want.code || strings.Contains(seen, "[y/N]") || removals(server) != 0 {
			t.Errorf("exit code = %d and %d removals, want %d, no question and no removal:\n%s", got.code, removals(server), want.code, seen)
		}
	}
}

func TestRemoveWithNobodyToAskNeedsYes(t *testing.T) {
	for name, test := range map[string]struct {
		terminal answers
		args     []string
	}{
		"a script that pipes a yes": {answers{}, nil},
		"nobody sees the question":  {answers{stdin: true}, nil},
		"nobody can type":           {answers{stderr: true}, nil},
		"a program that reads JSON": {answers{typed: "y\n", stdin: true, stderr: true}, []string{"--json"}},
	} {
		t.Run(name, func(t *testing.T) {
			server := removePlane(t)
			got, seen := runWithTerminal(t, test.terminal, removeArgs(server.URL, test.args...)...)
			if got.code != 2 || got.stdout != "" || removals(server) != 0 {
				t.Errorf("got %+v and %d removals, want exit code 2 and none", got, removals(server))
			}
			requireSays(t, got.stderr+seen, "--yes")
			if strings.Contains(got.stderr+seen, "[y/N]") {
				t.Errorf("the command asks, and nobody can answer:\n%s", got.stderr+seen)
			}
		})
	}
	if help := requireAnswer(t, runCommand(t, "project", "remove", "--help")); regexp.MustCompile(`-y\b`).MatchString(strings.ReplaceAll(help, "--yes", "")) {
		t.Errorf("--yes has a short form, which a person types without a thought:\n%s", help)
	}
}

func TestALineTypedBeforeTheQuestionIsNoAnswer(t *testing.T) {
	for typed, want := range map[string]int{"\n": 4, "y\n": 0} {
		server := removePlane(t)
		got, seen := runWithTerminal(t, answers{typed: typed, stdin: true, stderr: true, early: "y\n"}, removeArgs(server.URL)...)
		if got.code != want || (removals(server) == 1) != (want == 0) {
			t.Errorf("the answer %q after an early y: exit code = %d and %d removals, want %d; the terminal shows:\n%s", typed, got.code, removals(server), want, seen)
		}
	}
}

func TestRemoveInTheBackgroundOfAShellNeedsYes(t *testing.T) {
	server := removePlane(t)
	person := terminaltest.Sit(t)
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	shell := exec.CommandContext(ctx, "/bin/sh", append([]string{"-c", `set -m; "$0" "$@" & wait $!; echo "ended with $?"`, program}, removeArgs(server.URL)...)...)
	shell.Env = append(os.Environ(), asTsuneEnv+"=1")
	shell.Stdin, shell.Stdout, shell.Stderr = person.Terminal, person.Terminal, person.Terminal
	shell.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := shell.Run(); err != nil {
		t.Errorf("the shell: %v", err)
	}
	seen := person.SeenAll(t)
	requireSays(t, seen, "--yes", "ended with 2")
	if strings.Contains(seen, "[y/N]") || removals(server) != 0 {
		t.Errorf("%d removals, want none and no question:\n%s", removals(server), seen)
	}
}

func TestCtrlCAtTheQuestionRemovesNothing(t *testing.T) {
	server := removePlane(t)
	screen, terminal := terminaltest.Open(t)
	terminal.Fd()
	ctx, interrupt := context.WithCancel(t.Context())
	defer interrupt()
	go func() {
		var seen []byte
		for part := make([]byte, 256); ; {
			n, err := screen.Read(part)
			if seen = append(seen, part[:n]...); bytes.Contains(seen, []byte("[y/N]")) {
				interrupt()
			}
			if err != nil {
				return
			}
		}
	}()
	ended := make(chan int, 1)
	go func() {
		ended <- Execute(ctx, removeArgs(server.URL), terminal, io.Discard, terminal, "test")
	}()
	select {
	case code := <-ended:
		if code != 130 || removals(server) != 0 {
			t.Errorf("exit code = %d and %d removals, want 130 and none", code, removals(server))
		}
	case <-time.After(10 * time.Second):
		t.Error("Ctrl+C does not end the question")
	}
}
