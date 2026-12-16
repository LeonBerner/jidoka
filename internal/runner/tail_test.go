package runner

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// syncBuffer is a buffer TailLines writes to while the test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func waitFor(t *testing.T, out *syncBuffer, want string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); out.String() != want; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("copied %q, want %q", out.String(), want)
		}
	}
}

func appendTo(t *testing.T, path, text string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

// The log need not exist yet, and a line is copied only once it has ended.
func TestTailLinesCopiesEachLineOnceItEnds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	var out syncBuffer
	stop := TailLines(func() (*os.File, error) { return os.Open(path) }, &out)
	defer stop()
	appendTo(t, path, event(1)+event(2)[:10])
	waitFor(t, &out, event(1))
	appendTo(t, path, event(2)[10:])
	waitFor(t, &out, event(1)+event(2))
	appendTo(t, path, event(3))
	stop()
	if got, want := out.String(), event(1)+event(2)+event(3); got != want {
		t.Fatalf("after stop, copied %q, want %q", got, want)
	}
}

// A line longer than MaxEventLineBytes that has not ended can hold no event,
// so the tail stops reading the log rather than read it again each time.
func TestTailLinesGivesUpAtALineThatNeverEnds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	appendTo(t, path, strings.Repeat("a", MaxEventLineBytes+1))
	var opens atomic.Int32
	var out syncBuffer
	stop := TailLines(func() (*os.File, error) { opens.Add(1); return os.Open(path) }, &out)
	for deadline := time.Now().Add(5 * time.Second); opens.Load() == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the tail never opened the log")
		}
	}
	time.Sleep(3 * tailInterval)
	appendTo(t, path, "\n"+event(1))
	stop()
	if opens.Load() != 1 || out.String() != "" {
		t.Fatalf("opened the log %d times and copied %q", opens.Load(), out.String())
	}
}
