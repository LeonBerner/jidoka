package e2brunner

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func event(sequence int) string {
	return fmt.Sprintf(`{"sequence":%d,"type":"step.started"}`+"\n", sequence)
}

func openTestSpool(t *testing.T) (*spool, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "runs", fixtureRun, "events.jsonl")
	spool, err := openSpool(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(spool.close)
	return spool, path
}

func TestTheSpoolKeepsWholeEventsAcrossChunks(t *testing.T) {
	spool, path := openTestSpool(t)
	stream := event(1) + "not json\n" + event(1) + event(2) + event(3)
	for start := 0; start < len(stream); start += 5 {
		spool.write([]byte(stream[start:min(start+5, len(stream))]))
	}
	spool.write([]byte(`{"sequence":4`))
	if got, want := readFile(path), event(1)+event(2)+event(3); got != want {
		t.Fatalf("spool = %q, want %q", got, want)
	}
}

// A new stream can start in the middle of a line, and lose events. The spool
// drops the piece, skips what it lost, and catches up from the event log.
func TestTheSpoolCatchesUpAfterABrokenStream(t *testing.T) {
	spool, path := openTestSpool(t)
	spool.write([]byte(event(1) + event(2)[:5]))
	spool.restart()
	spool.write([]byte(event(3)[9:] + event(4) + event(5)))
	if got := readFile(path); got != event(1) || !spool.behind {
		t.Fatalf("spool = %q, behind = %v", got, spool.behind)
	}
	spool.catchUp([]byte(event(1) + event(2) + event(3) + event(4) + `{"sequ`))
	spool.write([]byte(event(4) + event(5)))
	if got, want := readFile(path), event(1)+event(2)+event(3)+event(4)+event(5); got != want || spool.behind {
		t.Fatalf("spool = %q, want %q", got, want)
	}
}

func TestTheSpoolStopsAtItsLimits(t *testing.T) {
	spool, path := openTestSpool(t)
	spool.lineLimit = len(event(1))
	spool.write([]byte(event(1) + `{"sequence":2,"data":"` + strings.Repeat("x", 64) + "\"}\n" + event(2)))
	if got := readFile(path); got != event(1)+event(2) {
		t.Fatalf("a line over the limit was kept: %q", got)
	}
	spool.fileLimit = int64(3 * len(event(1)))
	spool.write([]byte(event(3) + event(4) + event(5)))
	if got := readFile(path); got != event(1)+event(2)+event(3) {
		t.Fatalf("the spool grew past its limit: %q", got)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("spool mode = %v, err = %v", info.Mode(), err)
	}
}
