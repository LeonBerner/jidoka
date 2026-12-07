# Spike results: a gate wait with a timeout, across a control-plane restart

Throwaway code for [#88](https://github.com/LeonBerner/jidoka/issues/88). The decision is
[ADR 0013](../../docs/adr/0013-durable-execution-with-dbos.md) on `main`.

`main.go` runs one gate on DBOS Transact v1.10.0 or River v0.51.2, on SQLite or PostgreSQL 17.
The gate has a 6 s timeout. `run.sh` starts it, kills the process with `SIGKILL` 1.5 s later,
waits 1 s and starts a new process. The new process waits for the outcome (`timeout`), or
approves the gate 1 s after it starts (`approve`). `upgrade.sh` resumes the gate from a
different binary.

Measured on an Apple M-series laptop, Go 1.27.3, PostgreSQL in Docker, three repetitions:

```
engine db        scenario rep     ready_ms   past_dl_ms   approve_ms outcome
dbos   sqlite    timeout  1             14            6            - timed_out x1
dbos   sqlite    approve  1             17        -2348            6 approved x1
dbos   postgres  timeout  1             45           37            - timed_out x1
dbos   postgres  approve  1             44        -2250           46 approved x1
river  sqlite    timeout  1             18           46            - timed_out x1
river  sqlite    approve  1             18        -2342            3 approved x1
river  postgres  timeout  1             38        16007            - timed_out x1
river  postgres  approve  1             35        -2272            8 approved x1
dbos   sqlite    timeout  2             22            5            - timed_out x1
dbos   sqlite    approve  2             18        -2340            5 approved x1
dbos   postgres  timeout  2             41           40            - timed_out x1
dbos   postgres  approve  2             42        -2313           53 approved x1
river  sqlite    timeout  2             18           35            - timed_out x1
river  sqlite    approve  2             16        -2343            3 approved x1
river  postgres  timeout  2             41        15312            - timed_out x1
river  postgres  approve  2             37        -2357            9 approved x1
dbos   sqlite    timeout  3             17            4            - timed_out x1
dbos   sqlite    approve  3             17        -1364         1006 approved x1
dbos   postgres  timeout  3             41           42            - timed_out x1
dbos   postgres  approve  3             52        -2296           34 approved x1
river  sqlite    timeout  3             18        12943            - timed_out x1
river  sqlite    approve  3             19        -2342            2 approved x1
river  postgres  timeout  3             41        15633            - timed_out x1
river  postgres  approve  3             38        -2314           14 approved x1
```

- `ready_ms`: from starting the new process to the engine being ready, recovery included.
- `past_dl_ms`: how long after the gate's original deadline the outcome was recorded.
  A negative number is an approval before the deadline.
- `approve_ms`: from the approval to the recorded outcome.
- `outcome xN`: the outcome and how many times it was recorded. Every run recorded one.

What explains the numbers:

- Both engines kept the gate through `SIGKILL`, and each gate ended once.
- DBOS records the `Recv` deadline as a step, so a recovered workflow waits only for the time
  that is left. It timed out 4 to 42 ms after the original deadline.
- River timed out 13 to 16 s late in 4 of 6 runs. River's scheduler runs only on the leader,
  and the killed process still held the leader lease. The lease lasts `ElectInterval` (5 s)
  plus 10 s of padding (`internal/leadership/elector.go`). Jidoka's own lease is 45 s
  (`internal/controlplane/leader.go`), so the sweeper today can be later still.
- One DBOS approval on SQLite took 1006 ms, against 5 to 6 ms in the other two runs. SQLite has
  no `LISTEN`, and DBOS falls back to a 1 s poll (`DBRetryInterval`). The cause of that one slow
  wakeup is inferred, not traced.
- DBOS on PostgreSQL takes about 40 ms to approve, through `LISTEN`/`NOTIFY`. River's approval
  is the spike's own conditional `UPDATE`, which is why it is faster. River gives no signal
  primitive outside River Pro.

`upgrade.sh`, DBOS on SQLite:

```
version=fixed exit=0 outcome=timed_out
version=binary exit=1 outcome=error: no outcome after 30s
```

With a fixed `ApplicationVersion`, a new binary recovers the waiting gate. With DBOS's default,
a hash of the binary, the new binary does not recover the gate, and it never ends.

Run it again with `./run.sh` and `./upgrade.sh`. `run.sh` needs Docker.
