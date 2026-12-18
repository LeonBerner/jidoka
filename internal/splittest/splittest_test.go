package splittest

import (
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	os.Exit(Main(m))
}

// standInEnv makes the stand-in tests run, in the binary a test of Main starts. The value is
// the name of the stand-in that fails, if any.
const standInEnv = "SPLITTEST_STAND_IN"

func standIn(t *testing.T) {
	failing, ok := os.LookupEnv(standInEnv)
	if !ok {
		t.Skip("a stand-in for a test of Main")
	}
	t.Logf("process %d", os.Getpid())
	if t.Name() == failing {
		t.Error("fails as asked")
	}
}

func TestStandInOne(t *testing.T)   { standIn(t) }
func TestStandInTwo(t *testing.T)   { standIn(t) }
func TestStandInThree(t *testing.T) { standIn(t) }
func TestStandInFour(t *testing.T)  { standIn(t) }

// runStandIns runs this binary on the stand-ins as go test would, in two processes, with
// failing the stand-in that fails. It returns the output, the processes the stand-ins ran in,
// and the error. The processes are only 0 when the stand-ins ran in the one this test started.
func runStandIns(t *testing.T, failing string, args ...string) (string, map[int]bool, error) {
	t.Helper()
	command := exec.Command(os.Args[0], append([]string{"-test.run=^TestStandIn", "-test.v"}, args...)...)
	command.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool { return strings.HasPrefix(entry, childEnv+"=") })
	// The stand-ins get slots of their own: this test's process holds one of the machine's, and
	// on a machine with few cores the stand-ins would wait for it forever.
	command.Env = append(command.Env, ProcessesEnv+"=2", standInEnv+"="+failing, "TMPDIR="+t.TempDir())
	output, err := command.CombinedOutput()
	processes := map[int]bool{}
	for _, match := range process.FindAllStringSubmatch(string(output), -1) {
		pid, _ := strconv.Atoi(match[1])
		processes[pid] = true
	}
	if processes[command.Process.Pid] {
		processes = map[int]bool{0: true}
	}
	return string(output), processes, err
}

var process = regexp.MustCompile(`process (\d+)`)

func TestEachStandInRunsOnceAndTheyShareMoreThanOneProcess(t *testing.T) {
	output, processes, err := runStandIns(t, "")
	if err != nil {
		t.Fatalf("%v:\n%s", err, output)
	}
	for _, name := range []string{"TestStandInOne", "TestStandInTwo", "TestStandInThree", "TestStandInFour"} {
		if n := strings.Count(output, "--- PASS: "+name+" "); n != 1 {
			t.Errorf("%s passed %d times:\n%s", name, n, output)
		}
	}
	if len(processes) < 2 || processes[0] {
		t.Errorf("the stand-ins ran in processes %v, want two the run started:\n%s", processes, output)
	}
	if lines := strings.Count(output, "\nPASS\n"); lines != 1 || !strings.HasSuffix(output, "\nPASS\n") {
		t.Errorf("the output has %d status lines, want one PASS at its end:\n%s", lines, output)
	}
}

func TestAFailureInOneProcessFailsTheRun(t *testing.T) {
	output, _, err := runStandIns(t, "TestStandInThree")
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
		t.Fatalf("err = %v, want exit status 1:\n%s", err, output)
	}
	if !strings.Contains(output, "--- FAIL: TestStandInThree ") || !strings.Contains(output, "--- PASS: TestStandInFour ") {
		t.Errorf("want TestStandInThree to fail and the others to pass:\n%s", output)
	}
	if strings.Contains(output, "\nPASS\n") || !strings.HasSuffix(output, "\nFAIL\n") {
		t.Errorf("want one FAIL at the end and no PASS:\n%s", output)
	}
}

func TestARunPatternThatNamesSubtestsRunsInOneProcess(t *testing.T) {
	output, processes, err := runStandIns(t, "", "-test.run=^TestStandIn/x")
	if err != nil {
		t.Fatalf("%v:\n%s", err, output)
	}
	if !processes[0] || len(processes) != 1 {
		t.Errorf("the stand-ins ran in processes %v, want only the one the run started:\n%s", processes, output)
	}
}
