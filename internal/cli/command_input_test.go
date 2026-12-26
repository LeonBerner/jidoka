package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

const maxCall = 1 << 20

const textLikeACommand = "--repo evil/other\n-\n$(touch owned) `touch owned`\n--yes --key x\n@file\n\nFix the \"toast\"\t%s\n"

var namedKey = regexp.MustCompile(`--key[ =]([A-Za-z0-9_-]+)`)

type unreadInput struct{ t *testing.T }

func (r unreadInput) Read([]byte) (int, error) {
	r.t.Error("the command reads stdin, and nobody told it to")
	return 0, io.EOF
}

type endlessInput struct{ read int }

func (r *endlessInput) Read(into []byte) (int, error) {
	r.read += len(into)
	return copy(into, strings.Repeat("a", len(into))), nil
}

type blockedInput struct {
	once          sync.Once
	asked, closed chan struct{}
}

func (r *blockedInput) Read([]byte) (int, error) {
	r.once.Do(func() { close(r.asked) })
	<-r.closed
	return 0, io.EOF
}

func runWithInput(t *testing.T, stdin io.Reader, args ...string) commandRun {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var stdout, stderr bytes.Buffer
	code := Execute(ctx, args, stdin, &stdout, &stderr, "test")
	return commandRun{code, stdout.String(), stderr.String()}
}

func requireInterruptWhileItReads(t *testing.T, args ...string) {
	t.Helper()
	stdin := &blockedInput{asked: make(chan struct{}), closed: make(chan struct{})}
	t.Cleanup(func() { close(stdin.closed) })
	ctx, interrupt := context.WithCancel(t.Context())
	defer interrupt()
	ended := make(chan commandRun, 1)
	go func() {
		var stdout, stderr bytes.Buffer
		code := Execute(ctx, args, stdin, &stdout, &stderr, "test")
		ended <- commandRun{code, stdout.String(), stderr.String()}
	}()
	select {
	case <-stdin.asked:
	case got := <-ended:
		t.Fatalf("got %+v, want the command to read stdin", got)
	}
	interrupt()
	select {
	case got := <-ended:
		requireError(t, got, 130, "interrupted")
	case <-time.After(5 * time.Second):
		t.Error("Ctrl+C does not end the command while it reads stdin")
	}
}

func callsOf(server *recordingServer, procedure string) int {
	calls := 0
	for _, call := range server.seen() {
		if call.path == "/api"+procedure {
			calls++
		}
	}
	return calls
}

type discarded struct{ header http.Header }

func (d discarded) Header() http.Header            { return d.header }
func (d discarded) Write(body []byte) (int, error) { return len(body), nil }
func (d discarded) WriteHeader(int)                {}

func loseAnswer(handler http.Handler, instead func(w http.ResponseWriter, r *http.Request) bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(discarded{http.Header{}}, r)
		if !instead(w, r) {
			panic(http.ErrAbortHandler)
		}
	}
}

func writeText(t *testing.T, text string) (path string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "a prompt.md")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func requireNextCommands(t *testing.T, text, configPath string, commands ...string) {
	t.Helper()
	requireCommandsExist(t, text)
	for _, command := range commands {
		hints := hintedCommands(text, command)
		if len(hints) == 0 {
			t.Errorf("want the next command %q in:\n%s", command, text)
		}
		for _, hint := range hints {
			if !strings.Contains(hint, strings.TrimSpace(configFlag(configPath))) {
				t.Errorf("the hint %q works on another configuration, want%s in it", hint, configFlag(configPath))
			}
		}
	}
}
