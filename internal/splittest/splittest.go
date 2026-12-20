// Package splittest runs a package's tests in several processes of its test binary at once.
//
// A test that sets the process's environment with t.Setenv cannot call t.Parallel. So a package
// whose tests put fakes on PATH or move HOME runs one test at a time. Main runs such a package's
// top-level tests in a few processes instead, each with an environment of its own. It keeps the
// processes of all the packages that go test runs at once to the machine's cores.
package splittest

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const (
	// childEnv marks a process Main started, which runs its share of the tests itself.
	childEnv = "JIDOKA_SPLITTEST_CHILD"
	// ProcessesEnv sets how many processes Main runs at once on this machine, for all the
	// packages go test runs together. 1 runs each package's tests in its own process.
	ProcessesEnv = "JIDOKA_TEST_PROCESSES"
)

// Main runs m's tests and returns the exit code for os.Exit. Call it from TestMain where it
// would call m.Run. It runs m.Run in this process in three cases:
//   - This process is one that Main started.
//   - The flags ask for something only one process can do: a list, benchmarks, fuzzing, a
//     profile, coverage or a -run pattern that names subtests.
//   - There is one test or one process.
//
// Otherwise it splits the tests that -run selects into groups. It runs each group in a process
// of this binary with the same flags, at most ProcessesEnv at once. It prints each process's
// output whole when it ends, so -v and -json read as from one process.
func Main(m *testing.M) int {
	if os.Getenv(childEnv) != "" {
		return m.Run()
	}
	flag.Parse()
	processes := processCount()
	if processes < 2 || !splittable() {
		return m.Run()
	}
	tests, err := list()
	if err != nil {
		fmt.Fprintf(os.Stderr, "splittest: list the tests: %v\n", err)
		return 2
	}
	if len(tests) < 2 {
		return m.Run()
	}
	return run(tests, processes)
}

func processCount() int {
	if value := os.Getenv(ProcessesEnv); value != "" {
		n, err := strconv.Atoi(value)
		if err == nil {
			return n
		}
	}
	return runtime.GOMAXPROCS(0)
}

// splittable reports whether the flags leave nothing that needs one process.
func splittable() bool {
	for _, name := range []string{"test.list", "test.bench", "test.fuzz", "test.cpuprofile", "test.memprofile", "test.blockprofile", "test.mutexprofile", "test.trace", "test.coverprofile"} {
		if f := flag.Lookup(name); f != nil && f.Value.String() != "" {
			return false
		}
	}
	run := flag.Lookup("test.run")
	return run == nil || !strings.Contains(run.Value.String(), "/")
}

// list returns the top-level tests -run selects, in the order the binary has them.
func list() ([]string, error) {
	pattern := "."
	if run := flag.Lookup("test.run"); run != nil && run.Value.String() != "" {
		pattern = run.Value.String()
	}
	command := exec.Command(os.Args[0], "-test.list="+pattern)
	command.Env = append(os.Environ(), childEnv+"=1")
	command.Stderr = os.Stderr
	output, err := command.Output()
	if err != nil {
		return nil, err
	}
	var tests []string
	for line := range strings.Lines(string(output)) {
		name := strings.TrimSpace(line)
		// Benchmarks run only with -bench, which keeps the tests in one process.
		if (strings.HasPrefix(name, "Test") || strings.HasPrefix(name, "Example") || strings.HasPrefix(name, "Fuzz")) && !strings.ContainsAny(name, " \t") {
			tests = append(tests, name)
		}
	}
	return tests, nil
}

// passFlags are the flags this process was given, for each child, but for those Main sets.
func passFlags() []string {
	var args []string
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "test.run", "test.list", "test.testlogfile":
			return
		}
		args = append(args, "-"+f.Name+"="+f.Value.String())
	})
	return args
}

// run deals the tests into twice as many groups as processes. So neighbours in a file, which
// often cost alike, land in different groups. A process that ends early takes the next group.
func run(tests []string, processes int) int {
	groups := make([][]string, min(2*processes, len(tests)))
	for i, test := range tests {
		groups[i%len(groups)] = append(groups[i%len(groups)], test)
	}
	logs, err := os.MkdirTemp("", "splittest-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "splittest: %v\n", err)
		return 2
	}
	defer os.RemoveAll(logs)
	args := passFlags()
	failFast := flag.Lookup("test.failfast") != nil && flag.Lookup("test.failfast").Value.String() == "true"

	var (
		printing sync.Mutex
		failed   bool
		next     = make(chan int)
		done     sync.WaitGroup
	)
	logFiles := make([]string, len(groups))
	for range min(processes, len(groups)) {
		done.Go(func() {
			for i := range next {
				logFiles[i] = filepath.Join(logs, strconv.Itoa(i)+".log")
				release := takeSlot(processes)
				output, ok := runGroup(groups[i], args, logFiles[i])
				release()
				printing.Lock()
				_, _ = os.Stdout.Write(output)
				failed = failed || !ok
				printing.Unlock()
			}
		})
	}
	for i := range groups {
		printing.Lock()
		stop := failed && failFast
		printing.Unlock()
		if stop {
			break
		}
		next <- i
	}
	close(next)
	done.Wait()

	if err := mergeTestLogs(logFiles); err != nil {
		fmt.Fprintf(os.Stderr, "splittest: %v\n", err)
		failed = true
	}
	// Under go test -json, the binary frames its status line as test2json expects.
	prefix := ""
	if v := flag.Lookup("test.v"); v != nil && v.Value.String() == "test2json" {
		prefix = "\x16"
	}
	if failed {
		fmt.Print(prefix, "FAIL\n")
		return 1
	}
	fmt.Print(prefix, "PASS\n")
	return 0
}

// statusLine is a line a test binary prints at its end, or when it ran no tests. The parent
// prints the one status line for all the processes.
var statusLine = regexp.MustCompile(`^\x16?(PASS|FAIL|testing: warning: no tests to run)\n?$`)

// runGroup runs one group's tests in a child process and returns what it printed, less its
// status line, and whether it passed.
func runGroup(tests []string, args []string, logFile string) ([]byte, bool) {
	quoted := make([]string, len(tests))
	for i, test := range tests {
		quoted[i] = regexp.QuoteMeta(test)
	}
	command := exec.Command(os.Args[0], append([]string{"-test.run=^(" + strings.Join(quoted, "|") + ")$", "-test.testlogfile=" + logFile}, args...)...)
	command.Env = append(os.Environ(), childEnv+"=1")
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	err := command.Run()
	var kept bytes.Buffer
	for line := range strings.Lines(output.String()) {
		if !statusLine.MatchString(line) {
			kept.WriteString(line)
		}
	}
	if err != nil && !strings.HasSuffix(kept.String(), "\n") && kept.Len() > 0 {
		kept.WriteString("\n")
	}
	if err != nil {
		fmt.Fprintf(&kept, "splittest: the process that ran %s: %v\n", strings.Join(tests, ", "), err)
	}
	return kept.Bytes(), err == nil
}

// mergeTestLogs writes what every child read into this process's -test.testlogfile. So go test
// caches a result only while those files and variables stay as they were. Each child's log
// begins in the package's directory, so a chdir in one does not move the next.
func mergeTestLogs(logFiles []string) error {
	testlog := flag.Lookup("test.testlogfile")
	if testlog == nil || testlog.Value.String() == "" {
		return nil
	}
	directory, err := os.Getwd()
	if err != nil {
		return err
	}
	var merged bytes.Buffer
	merged.WriteString("# test log\n")
	for _, path := range logFiles {
		file, err := os.Open(path)
		if err != nil {
			continue
		}
		fmt.Fprintf(&merged, "chdir %s\n", directory)
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for scanner.Scan() {
			if line := scanner.Text(); line != "# test log" {
				merged.WriteString(line + "\n")
			}
		}
		_ = file.Close()
		if err := scanner.Err(); err != nil {
			return err
		}
	}
	return os.WriteFile(testlog.Value.String(), merged.Bytes(), 0o666)
}
