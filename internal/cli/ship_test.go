package cli

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// The merge step runs git in a workspace an agent prepared, so nothing it
// starts may inherit the hand-off and write a pull request of its own.
func TestNothingJidokaMergeStartsGetsTheHandoff(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	// The runner passes the hand-off open across exec, as a dup is and
	// os.Pipe's descriptors are not. The hand-off owns the dup.
	fd, err := syscall.Dup(int(writer.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(runnerv1.HandoffFDEnv, strconv.Itoa(fd))
	opened, ok := handoff().(*os.File)
	if !ok {
		t.Fatal("no hand-off")
	}
	defer opened.Close()
	child := exec.Command("/bin/sh", "-c", `printf forged >&"$1"`, "sh", strconv.Itoa(fd))
	if err := child.Run(); err == nil {
		t.Fatal("a child of jidoka merge wrote to the hand-off")
	}
}
