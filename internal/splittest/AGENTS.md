# internal/splittest

Runs a package's tests in several processes of its test binary at once.

## Owns

- `internal/splittest`: `Main`, which a package's `TestMain` calls in place of `m.Run`.

## Invariants

- It is for the packages whose tests take longest in sum. Tests that change the process's
  environment (`t.Setenv`, a fake `gh` on `PATH`, a moved `HOME`) cannot call `t.Parallel`.
  Tests that can call it would still not count against the machine's slots below.
- A process it starts runs its share of the tests with `m.Run`. It gets the flags `go test` gave,
  except `-run`, which names its share, and `-test.testlogfile`, which is its own. It merges the
  processes' test logs into the one `go test` reads, so a cached result still notices a file or
  variable a test read.
- It runs everything in one process when the flags ask for something only one can do: `-list`,
  `-bench`, `-fuzz`, a profile, `-coverprofile`, or a `-run` pattern with a `/`.
- It prints each process's output whole when the process ends, and one `PASS` or `FAIL` at the
  end, so `-v` and `-json` read as from one process.
- The processes of every package that `go test` runs share `JIDOKA_TEST_PROCESSES` slots. The
  default is `GOMAXPROCS`. Each slot is a `flock` in the temporary folder. More processes than cores
  only slow every test down and fail those that wait for a deadline. `JIDOKA_TEST_PROCESSES=1` runs
  each package in one process.
- A `TestMain` does its once-per-process setup before `Main`, and can hand what the processes can
  share to them in the environment, as `internal/e2e` hands over the `jidoka` it built.

## Tests

- `go test ./internal/splittest` (contract): runs its own binary on stand-in tests.
