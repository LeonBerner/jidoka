package sandbox

import (
	"bufio"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// streamLog starts the unified log stream that a watch reads. Tests replace it.
var streamLog = func(predicate string) *exec.Cmd {
	stream := exec.Command("/usr/bin/log", "stream", "--style", "ndjson", "--predicate", predicate)
	// It runs beside the step, which could read its environment.
	stream.Env = []string{}
	return stream
}

var (
	// watchStart bounds how long a watch waits for the log stream to start.
	watchStart = 3 * time.Second
	// watchSettle is how long a watch keeps reading after a process ends, for
	// its last denials to arrive. They take milliseconds.
	watchSettle = 500 * time.Millisecond
)

const (
	// shownDenials caps the denials a block names; the block's header and
	// footer bring it to at most 20 lines.
	shownDenials = 17
	// shownTarget caps how much of a long path or service name is shown.
	shownTarget = 200
	// keptDenials caps how many distinct denials a watch remembers.
	keptDenials = 1000
)

// denialMessage is the kernel's message for one denial, before the tag:
// "Sandbox: cat(4242) deny(1) file-read-data /Users/me/.npmrc".
var denialMessage = regexp.MustCompile(`^Sandbox: (.+)\(\d+\) deny\(\d+\) (\S+)(?: (.+))?$`)

// denial is one operation the sandbox refused, keyed by what it refused.
type denial struct {
	operation, target string
}

// predicate selects this policy's denials. A tag is letters, digits and
// hyphens, so it cannot change the predicate.
func (p Policy) predicate() string {
	return fmt.Sprintf(`senderImagePath ENDSWITH "/Sandbox" AND eventMessage ENDSWITH "%s"`, p.Tag)
}

// watchUnifiedLog records what Seatbelt denies the policy from now until the
// returned stop is called. The kernel reports Seatbelt denials only to live
// log streams, never to log show, so a watch streams the log for as long as a
// process runs.
//
// stop(false) discards what was recorded and returns "". stop(true) returns a
// short block naming each distinct denial, for the output of a process that
// failed; "" when there were none; or a hint naming the command to run when
// the log could not be read.
func watchUnifiedLog(p Policy) (stop func(explain bool) string) {
	w := &watch{policy: p, seen: map[denial]string{}, done: make(chan struct{})}
	w.start()
	return w.stop
}

type watch struct {
	policy  Policy
	command *exec.Cmd
	// failure says why the log could not be read, when it could not.
	failure string
	done    chan struct{}

	mu sync.Mutex
	// seen maps each distinct denial to the process it first denied.
	seen  map[denial]string
	order []denial
}

func (w *watch) start() {
	w.command = streamLog(w.policy.predicate())
	output, err := w.command.StdoutPipe()
	if err == nil {
		err = w.command.Start()
	}
	if err != nil {
		w.failure = err.Error()
		w.command = nil
		close(w.done)
		return
	}
	started := make(chan struct{})
	go w.read(output, started)
	select {
	case <-started:
	case <-w.done:
		w.failure = "the log stream ended"
	case <-time.After(watchStart):
		w.failure = fmt.Sprintf("the log stream did not start within %s", watchStart)
	}
}

// read records each denial the stream reports. The stream's first line says
// which predicate it filters with, once it is ready.
func (w *watch) read(output io.Reader, started chan<- struct{}) {
	defer close(w.done)
	lines := bufio.NewScanner(output)
	lines.Buffer(make([]byte, 64<<10), 1<<20)
	for lines.Scan() {
		if started != nil {
			close(started)
			started = nil
			continue
		}
		var event struct {
			Message string `json:"eventMessage"`
		}
		if json.Unmarshal(lines.Bytes(), &event) == nil {
			w.record(event.Message)
		}
	}
}

func (w *watch) record(message string) {
	first, _, _ := strings.Cut(message, "\n")
	match := denialMessage.FindStringSubmatch(first)
	if match == nil {
		return
	}
	key := denial{operation: match[2], target: match[3]}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.seen[key]; ok || len(w.order) >= keptDenials {
		return
	}
	w.seen[key] = match[1]
	w.order = append(w.order, key)
}

func (w *watch) stop(explain bool) string {
	if w.command != nil {
		if explain && w.failure == "" {
			time.Sleep(watchSettle)
		}
		_ = w.command.Process.Kill()
		<-w.done
		_ = w.command.Wait()
	}
	if !explain {
		return ""
	}
	if w.failure != "" {
		return fmt.Sprintf("jidoka: could not read what the sandbox denied (%s); to see it, run the step again while this runs: log stream --style compact --predicate '%s'\n", w.failure, w.policy.predicate())
	}
	return w.block()
}

// block names each distinct denial. File denials come first, since
// runner.yaml can allow them; every process the sandbox starts is denied a few
// harmless sysctl reads and services, which come after, each group in the
// order it happened.
func (w *watch) block() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.order) == 0 {
		return ""
	}
	slices.SortStableFunc(w.order, func(a, b denial) int {
		return cmp.Compare(rank(a), rank(b))
	})
	var block strings.Builder
	noun := "operations"
	if len(w.order) == 1 {
		noun = "operation"
	}
	fmt.Fprintf(&block, "jidoka: sandbox denied %d %s during this step:\n", len(w.order), noun)
	for _, key := range w.order[:min(len(w.order), shownDenials)] {
		line := strings.TrimSpace(key.operation + " " + shorten(key.target))
		fmt.Fprintf(&block, "  %s (%s)\n", line, w.seen[key])
	}
	if hidden := len(w.order) - shownDenials; hidden > 0 {
		fmt.Fprintf(&block, "  and %d more\n", hidden)
	}
	block.WriteString("Allow paths with sandbox.read / sandbox.write in runner.yaml.\n")
	return block.String()
}

func rank(key denial) int {
	if strings.HasPrefix(key.operation, "file-") {
		return 0
	}
	return 1
}

// shorten keeps the end of a long target, where its file name is.
func shorten(target string) string {
	if len(target) <= shownTarget {
		return target
	}
	return "…" + strings.ToValidUTF8(target[len(target)-shownTarget:], "")
}
