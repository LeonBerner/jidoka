# internal/splittest

Runs a package's tests in several processes of its test binary at once. It is for the packages
whose tests take longest in sum.

## Owns

- `internal/splittest`: `Main`, which a package's `TestMain` calls in place of `m.Run`.

## Invariants

- **Why processes.** Tests that change the process's environment cannot call `t.Parallel`.
  Examples are `t.Setenv`, a fake `gh` on `PATH` and a moved `HOME`. Tests that can call
  `t.Parallel` would still not count against the machine's slots below.
- **A share of the tests.** Each process that `Main` starts runs its share of the tests with
  `m.Run`. It gets the flags that `go test` gave, with two exceptions. `-run` names its share,
  and `-test.testlogfile` is its own.
- **Test logs.** `Main` merges the processes' test logs into the one that `go test` reads. A
  cached result then still notices a file or variable that a test read.
- **One process when needed.** Some flags ask for something that only one process can do. These
  are `-list`, `-bench`, `-fuzz`, a profile, `-coverprofile` and a `-run` pattern with a `/`.
  With any of them, `Main` runs everything in one process.
- **Output.** `Main` prints each process's output whole when the process ends. At the end it
  prints one `PASS` or `FAIL`. `-v` and `-json` then read as if from one process.
- **Slots.** The processes of every package that `go test` runs share `JIDOKA_TEST_PROCESSES`
  slots. The default is `GOMAXPROCS`. Each slot is a `flock` in the temporary folder. More
  processes than cores only slow every test down, and fail the tests that wait for a deadline.
  `JIDOKA_TEST_PROCESSES=1` runs each package in one process.
- **Setup.** A `TestMain` does its once-per-process setup before `Main`. It can hand what the
  processes can share to them in the environment. For example, `internal/e2e` hands over the
  `jidoka` binary that it built.

## Tests

- `go test ./internal/splittest` (contract). It runs its own binary on stand-in tests.
