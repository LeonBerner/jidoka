package sandbox

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeLog makes watches read a stream that prints lines and then waits to be
// stopped, as log stream does. Without the header it prints nothing, like a
// stream that never starts.
func fakeLog(t *testing.T, header bool, messages ...string) (predicates *[]string) {
	t.Helper()
	var body strings.Builder
	if header {
		body.WriteString("Filtering the log data using ...\n")
	} else {
		messages = nil
	}
	for _, message := range messages {
		line, err := json.Marshal(map[string]any{"eventMessage": message, "processID": 0})
		if err != nil {
			t.Fatal(err)
		}
		body.Write(append(line, '\n'))
	}
	fixture := filepath.Join(t.TempDir(), "stream")
	if err := os.WriteFile(fixture, []byte(body.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	predicates = &[]string{}
	original := streamLog
	streamLog = func(predicate string) *exec.Cmd {
		*predicates = append(*predicates, predicate)
		return exec.Command("/bin/sh", "-c", `cat "$0"; exec sleep 60`, fixture)
	}
	settle := watchSettle
	watchSettle = 50 * time.Millisecond
	t.Cleanup(func() { streamLog, watchSettle = original, settle })
	return predicates
}

func TestWatchNamesEachDistinctDenialOnce(t *testing.T) {
	predicates := fakeLog(t, true,
		"Sandbox: node(41) deny(1) file-read-data /Users/me/.npmrc\njidoka-tag",
		"Sandbox: node(42) deny(1) file-read-data /Users/me/.npmrc\njidoka-tag",
		"Sandbox: open(43) deny(1) mach-lookup com.apple.coreservices.launchservicesd\njidoka-tag",
		"1 duplicate report for Sandbox: node(41) deny(1) file-read-data /Users/me/.npmrc",
		"Sandbox: sh(44) deny(1) process-exec*\njidoka-tag",
		"Sandbox: node(41) deny(1) file-write-create /Users/me/.cache/x\njidoka-tag",
	)
	got := watchUnifiedLog(Policy{Tag: "jidoka-tag"})(true)
	want := "jidoka: sandbox denied 4 operations during this step:\n" +
		"  file-read-data /Users/me/.npmrc (node)\n" +
		"  file-write-create /Users/me/.cache/x (node)\n" +
		"  mach-lookup com.apple.coreservices.launchservicesd (open)\n" +
		"  process-exec* (sh)\n" +
		"Allow paths with sandbox.read / sandbox.write in runner.yaml.\n"
	if got != want {
		t.Fatalf("block =\n%s\nwant\n%s", got, want)
	}
	if len(*predicates) != 1 || !strings.Contains((*predicates)[0], `eventMessage ENDSWITH "jidoka-tag"`) {
		t.Fatalf("predicates = %q", *predicates)
	}
}

func TestWatchCapsTheBlock(t *testing.T) {
	var messages []string
	for index := range 30 {
		messages = append(messages, fmt.Sprintf("Sandbox: cat(%d) deny(1) file-read-data /secret/%d\njidoka-tag", index, index))
	}
	messages = append(messages, "Sandbox: cat(1) deny(1) file-read-data /"+strings.Repeat("long/", 100)+"name\njidoka-tag")
	fakeLog(t, true, messages...)
	got := watchUnifiedLog(Policy{Tag: "jidoka-tag"})(true)
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) > 20 {
		t.Fatalf("block has %d lines:\n%s", len(lines), got)
	}
	if lines[0] != "jidoka: sandbox denied 31 operations during this step:" || lines[len(lines)-2] != "  and 14 more" {
		t.Fatalf("block =\n%s", got)
	}
	if shown := shorten("/" + strings.Repeat("long/", 100) + "name"); len(shown) > shownTarget+len("…") || !strings.HasSuffix(shown, "/long/name") {
		t.Fatalf("shorten = %q", shown)
	}
}

func TestWatchSaysNothingWithoutDenialsOrWhenNotAsked(t *testing.T) {
	fakeLog(t, true)
	if got := watchUnifiedLog(Policy{Tag: "jidoka-tag"})(true); got != "" {
		t.Fatalf("a failure without denials got %q", got)
	}
	fakeLog(t, true, "Sandbox: cat(1) deny(1) file-read-data /secret\njidoka-tag")
	started := time.Now()
	if got := watchUnifiedLog(Policy{Tag: "jidoka-tag"})(false); got != "" {
		t.Fatalf("a success got %q", got)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("stopping a watch on success took %s", elapsed)
	}
}

func TestWatchHintsWhenTheLogCannotBeRead(t *testing.T) {
	original, start := streamLog, watchStart
	t.Cleanup(func() { streamLog, watchStart = original, start })
	streamLog = func(string) *exec.Cmd { return exec.Command(filepath.Join(t.TempDir(), "no-log")) }
	got := watchUnifiedLog(Policy{Tag: "jidoka-tag"})(true)
	if !strings.HasPrefix(got, "jidoka: could not read what the sandbox denied (") || !strings.Contains(got, `log stream --style compact --predicate 'senderImagePath ENDSWITH "/Sandbox" AND eventMessage ENDSWITH "jidoka-tag"'`) || strings.Count(got, "\n") != 1 {
		t.Fatalf("missing log: %q", got)
	}

	fakeLog(t, false)
	watchStart = 100 * time.Millisecond
	began := time.Now()
	got = watchUnifiedLog(Policy{Tag: "jidoka-tag"})(true)
	if !strings.Contains(got, "the log stream did not start within 100ms") || strings.Count(got, "\n") != 1 {
		t.Fatalf("slow log: %q", got)
	}
	if elapsed := time.Since(began); elapsed > 2*time.Second {
		t.Fatalf("a log that never starts held the step for %s", elapsed)
	}
}
