----------------------------- MODULE RunLeases -----------------------------
(***************************************************************************)
(* Run leases and the retry after a lost runner. One job, the runs its     *)
(* workflow queues, the runners that claim and report on them, the sweep   *)
(* that ends each run whose lease ran out as a lost run, and the person    *)
(* who cancels the job or gives it a new turn. SKILL.md next to this file  *)
(* states the properties and every place the model departs from the code.  *)
(***************************************************************************)
EXTENDS Naturals, FiniteSets, TLC

CONSTANTS
    Runners,  \* runner tokens: a token's name is its runner's name
    NoRunner, \* the runner of a run that no runner has claimed
    Retries,  \* the pipeline's retry.runner_lost retries, 2 by default
    MaxRuns   \* how many runs the job can queue in one behavior

ASSUME
    /\ NoRunner \notin Runners
    /\ Retries \in Nat
    /\ MaxRuns \in Nat \ {0}

Runs == 1..MaxRuns

VARIABLES
    status,      \* runs.status, and "none" before the workflow queues the run
    runner,      \* runs.runner: the runner the run was handed to
    leaseOut,    \* runs.lease_expires_at <= now
    cancelAsked, \* runs.cancel_requested_at is set
    listed,      \* the runs a sweep listed (runstore.Expired) and has not handled
    job,         \* the job's state and Retried[RunnerLost]
    handedTo,    \* ghost: every runner each run was handed to
    turnStart,   \* ghost: the first run of the job's current turn
    swept,       \* ghost: the runs the sweep ended as lost
    strayHeard   \* ghost: the control plane acted for a runner that did not hold the run

vars == <<status, runner, leaseOut, cancelAsked, listed, job,
          handedTo, turnStart, swept, strayHeard>>

RunStates == {"none", "queued", "running", "interrupted", "settled", "cancelled"}

(* A job's state. "settled" is a turn that a run ended without a lost     *)
(* runner: in review, waiting at a gate, done, or failed at a step.        *)
(* "failed" is a job its runner was lost on more often than it retries.    *)
JobStates == {"working", "settled", "failed", "cancelled"}

Init ==
    /\ status = [r \in Runs |-> "none"]
    /\ runner = [r \in Runs |-> NoRunner]
    /\ leaseOut = [r \in Runs |-> FALSE]
    /\ cancelAsked = [r \in Runs |-> FALSE]
    /\ listed = {}
    /\ job = [state |-> "working", retried |-> 0]
    /\ handedTo = [r \in Runs |-> {}]
    /\ turnStart = 1
    /\ swept = {}
    /\ strayHeard = FALSE

Active(r) == status[r] \in {"queued", "running"}

\* The run is its job's turn: the job works, and nobody cancelled the run.
Turn(r) == job.state = "working" /\ ~cancelAsked[r]

Unqueued == {r \in Runs : status[r] = "none"}

\* The next run the workflow queues, or MaxRuns + 1 when the model has none left.
NextRun == IF Unqueued = {} THEN MaxRuns + 1
           ELSE CHOOSE r \in Unqueued : \A q \in Unqueued : r <= q

(* The control plane acts on a message from runner w about run r. The     *)
(* properties need w to hold r: r runs, and was handed to w.               *)
Heard(w, r) == strayHeard' = (strayHeard \/ ~(status[r] = "running" /\ runner[r] = w))

(* A run its runner ended keeps no lease: every read of                    *)
(* runs.lease_expires_at is of a running run, so the model drops it.       *)
DropLease(r) == leaseOut' = [leaseOut EXCEPT ![r] = FALSE]

(* jobs.Decide takes the end of a run whose runner was lost (runEnded,     *)
(* retryRun, Job.retry): the job works on and counts the retry while it    *)
(* has retries left, and fails once it has none.                           *)
LoseRun ==
    IF job.retried < Retries
    THEN job' = [job EXCEPT !.retried = @ + 1]
    ELSE job' = [job EXCEPT !.state = "failed"]

(***************************************************************************)
(* The job's workflow                                                      *)
(***************************************************************************)

(* Engine.queueRun: AwaitsRun finds the job working with no queued or      *)
(* running run, and jobstore.QueueRun queues one while the job still       *)
(* works. A retry's backoff is time, which is abstract here.               *)
QueueRun ==
    /\ job.state = "working"
    /\ \A r \in Runs : ~Active(r)
    /\ Unqueued # {}
    /\ status' = [status EXCEPT ![NextRun] = "queued"]
    /\ UNCHANGED <<runner, leaseOut, cancelAsked, listed, job,
                   handedTo, turnStart, swept, strayHeard>>

(***************************************************************************)
(* Runners and the control plane's checks. A runner may send any message   *)
(* about any run at any step: one the control plane refuses changes        *)
(* nothing, which every step allows. So the model covers a runner that     *)
(* crashed and sends nothing more, one that was cut off and reports late,  *)
(* and one that names another runner's run.                                *)
(***************************************************************************)

(* A runner's ready takes a queued run (Engine.Assign, jobstore.ClaimRun,  *)
(* runstore.Claim). The page of queued runs is read outside the            *)
(* transaction, so any run may be on it, and the claim takes it only while *)
(* it is still queued.                                                     *)
Claim(w, r) ==
    /\ status[r] = "queued"
    /\ status' = [status EXCEPT ![r] = "running"]
    /\ runner' = [runner EXCEPT ![r] = w]
    /\ leaseOut' = [leaseOut EXCEPT ![r] = FALSE]
    /\ handedTo' = [handedTo EXCEPT ![r] = @ \cup {w}]
    /\ UNCHANGED <<cancelAsked, listed, job, turnStart, swept, strayHeard>>

(* A heartbeat renews the lease (runnerSession.heartbeat, Server.ownedRun, *)
(* jobstore.RenewLease): only from the runner the run was handed to, and   *)
(* only while the run is running (LockRunning). Whether it answers stop    *)
(* changes nothing here: the runner reports next.                          *)
Heartbeat(w, r) ==
    /\ runner[r] = w
    /\ status[r] = "running"
    /\ leaseOut' = [leaseOut EXCEPT ![r] = FALSE]
    /\ Heard(w, r)
    /\ UNCHANGED <<status, runner, cancelAsked, listed, job,
                   handedTo, turnStart, swept>>

(* A runner reports that its run succeeded, failed, timed out or waits at  *)
(* a gate (runnerSession.complete, Engine.Complete, jobstore.CompleteRun), *)
(* past the same checks as a heartbeat. The job takes the run as its turn: *)
(* it works on (the merge gate run, a failed run's retry, or input that    *)
(* waited) or the turn settles.                                            *)
RunSettles(w, r) ==
    /\ runner[r] = w
    /\ status[r] = "running"
    /\ Turn(r)
    /\ status' = [status EXCEPT ![r] = "settled"]
    /\ \E next \in {"working", "settled"} : job' = [job EXCEPT !.state = next]
    /\ DropLease(r)
    /\ Heard(w, r)
    /\ UNCHANGED <<runner, cancelAsked, listed, handedTo, turnStart, swept>>

(* A runner stops a run by itself, as when it shuts down, and reports it   *)
(* cancelled while nobody cancelled the job. runs.Decide makes the run     *)
(* interrupted: its runner was lost.                                       *)
RunnerStopsRun(w, r) ==
    /\ runner[r] = w
    /\ status[r] = "running"
    /\ Turn(r)
    /\ status' = [status EXCEPT ![r] = "interrupted"]
    /\ LoseRun
    /\ DropLease(r)
    /\ Heard(w, r)
    /\ UNCHANGED <<runner, cancelAsked, listed, handedTo, turnStart, swept>>

(* A run someone cancelled ends as cancelled, whatever its runner reports, *)
(* and never moves its job (jobs.OutOfTurn).                               *)
CancelledRunEnds(w, r) ==
    /\ runner[r] = w
    /\ status[r] = "running"
    /\ ~Turn(r)
    /\ \E reported \in {"settled", "cancelled"} :
          status' = [status EXCEPT ![r] = IF cancelAsked[r] THEN "cancelled" ELSE reported]
    /\ DropLease(r)
    /\ Heard(w, r)
    /\ UNCHANGED <<runner, cancelAsked, listed, job, handedTo, turnStart, swept>>

(* The runner whose run the sweep ended as lost reports late: it crashed   *)
(* and restarted, or it was cut off and kept running. LockRunning finds    *)
(* the run no longer running, so the control plane answers a heartbeat     *)
(* with cancel and a completion with an error, and changes nothing.        *)
LateReportRefused(w, r) ==
    /\ r \in swept
    /\ runner[r] = w
    /\ UNCHANGED vars

\* A runner names another runner's run, and ownedRun refuses it.
ForeignReportRefused(w, r) ==
    /\ status[r] = "running"
    /\ runner[r] # w
    /\ UNCHANGED vars

(***************************************************************************)
(* Leases and the sweep                                                    *)
(***************************************************************************)

(* No heartbeat arrives in time: the runner crashed, is cut off, or is     *)
(* slow. Time is abstract, so any running run's lease may run out.         *)
LeaseRunsOut(r) ==
    /\ status[r] = "running"
    /\ ~leaseOut[r]
    /\ leaseOut' = [leaseOut EXCEPT ![r] = TRUE]
    /\ UNCHANGED <<status, runner, cancelAsked, listed, job,
                   handedTo, turnStart, swept, strayHeard>>

(* The leader's sweep (Engine.expireLeases) lists the running runs whose   *)
(* lease ran out (runstore.Expired) outside any transaction, then handles  *)
(* each one in a transaction of its own before it lists again.             *)
SweepLists ==
    /\ listed = {}
    /\ \E r \in Runs : status[r] = "running" /\ leaseOut[r] /\ r \notin listed
    /\ listed' = listed \cup {r \in Runs : status[r] = "running" /\ leaseOut[r]}
    /\ UNCHANGED <<status, runner, leaseOut, cancelAsked, job,
                   handedTo, turnStart, swept, strayHeard>>

(* jobstore.ExpireLease on a listed run that still runs with its lease run *)
(* out (LockRunning, and runstore.Expire's WHERE): the run ends            *)
(* interrupted and its job takes the lost runner, in one transaction.      *)
SweepEndsLostRun(r) ==
    /\ r \in listed
    /\ status[r] = "running"
    /\ leaseOut[r]
    /\ Turn(r)
    /\ listed' = listed \ {r}
    /\ status' = [status EXCEPT ![r] = "interrupted"]
    /\ swept' = swept \cup {r}
    /\ LoseRun
    /\ UNCHANGED <<runner, leaseOut, cancelAsked, handedTo, turnStart, strayHeard>>

\* The same for a run someone cancelled: it ends, and its job stays as it is.
SweepEndsCancelledRun(r) ==
    /\ r \in listed
    /\ status[r] = "running"
    /\ leaseOut[r]
    /\ ~Turn(r)
    /\ listed' = listed \ {r}
    /\ status' = [status EXCEPT ![r] = "interrupted"]
    /\ swept' = swept \cup {r}
    /\ UNCHANGED <<runner, leaseOut, cancelAsked, job, handedTo, turnStart, strayHeard>>

(* A listed run that ended, or whose runner renewed the lease, since the   *)
(* listing: ExpireLease returns ErrNotActive and the sweep moves on.       *)
SweepSkips(r) ==
    /\ r \in listed
    /\ ~(status[r] = "running" /\ leaseOut[r])
    /\ listed' = listed \ {r}
    /\ UNCHANGED <<status, runner, leaseOut, cancelAsked, job,
                   handedTo, turnStart, swept, strayHeard>>

(***************************************************************************)
(* A person                                                                *)
(***************************************************************************)

(* A person cancels the job (jobs.Cancel, runstore.StopForJob): its queued *)
(* run is cancelled, and its running run is asked to stop.                 *)
Cancel ==
    /\ job.state = "working"
    /\ job' = [job EXCEPT !.state = "cancelled"]
    /\ status' = [r \in Runs |-> IF status[r] = "queued" THEN "cancelled" ELSE status[r]]
    /\ cancelAsked' = [r \in Runs |-> cancelAsked[r] \/ status[r] = "running"]
    /\ UNCHANGED <<runner, leaseOut, listed, handedTo, turnStart, swept, strayHeard>>

(* A person's turn: a rerun, a reply to a job in review or a gate approval *)
(* (RunAgain, InputAdded, GateApproved), or a PR Steward requeue. A rerun  *)
(* and a requeue wait until no run of the job is queued or running (busy), *)
(* and the others come when none is. Lost runners count from zero again    *)
(* (Job.newTurn).                                                          *)
NewTurn ==
    /\ job.state \in {"settled", "failed", "cancelled"}
    /\ \A r \in Runs : ~Active(r)
    /\ job' = [state |-> "working", retried |-> 0]
    /\ turnStart' = NextRun
    /\ UNCHANGED <<status, runner, leaseOut, cancelAsked, listed,
                   handedTo, swept, strayHeard>>

Next ==
    \/ QueueRun
    \/ \E w \in Runners, r \in Runs :
          \/ Claim(w, r)
          \/ Heartbeat(w, r)
          \/ RunSettles(w, r)
          \/ RunnerStopsRun(w, r)
          \/ CancelledRunEnds(w, r)
          \/ LateReportRefused(w, r)
          \/ ForeignReportRefused(w, r)
    \/ \E r \in Runs :
          \/ LeaseRunsOut(r)
          \/ SweepEndsLostRun(r)
          \/ SweepEndsCancelledRun(r)
          \/ SweepSkips(r)
    \/ SweepLists
    \/ Cancel
    \/ NewTurn

Spec == Init /\ [][Next]_vars

RunnerSymmetry == Permutations(Runners)

(***************************************************************************)
(* Properties                                                              *)
(***************************************************************************)

TypeOK ==
    /\ status \in [Runs -> RunStates]
    /\ runner \in [Runs -> Runners \cup {NoRunner}]
    /\ leaseOut \in [Runs -> BOOLEAN]
    /\ cancelAsked \in [Runs -> BOOLEAN]
    /\ listed \subseteq Runs
    /\ job \in [state : JobStates, retried : 0..Retries]
    /\ handedTo \in [Runs -> SUBSET Runners]
    /\ turnStart \in 1..(MaxRuns + 1)
    /\ swept \subseteq Runs
    /\ strayHeard \in BOOLEAN

\* The runs of the job's current turn that a lost runner ended, leaving out
\* a run someone cancelled.
LostInTurn == {r \in Runs : r >= turnStart /\ status[r] = "interrupted" /\ ~cancelAsked[r]}

\* 1. A lost run is retried at most Retries times: a turn loses at most
\*    Retries + 1 runs to lost runners.
LostRunsWithinRetries == Cardinality(LostInTurn) <= Retries + 1

\*    The job fails when its last retry's runner is lost too, and not before.
FailsWhenRetriesRunOut == (Cardinality(LostInTurn) = Retries + 1) <=> (job.state = "failed")

\* 2. Two runners never hold the same run. The control plane hands a run to
\*    one runner at most, ever.
OneRunnerPerRun == \A r \in Runs : Cardinality(handedTo[r]) <= 1

\*    It acts on a heartbeat or a completion only from the runner that holds
\*    the run, so never from one whose run was ended as lost.
OnlyTheHolderIsHeard == ~strayHeard

\*    The sweep ends as lost only a run whose lease ran out, and the run stays
\*    ended with its lease run out: no heartbeat renews it afterwards.
SweepEndsOnlyRunOutLeases == \A r \in swept : status[r] = "interrupted" /\ leaseOut[r]

\*    The retry is a new run, and it is live only once the lost run ended: at
\*    most one live run is its job's turn.
OneLiveRunPerJob == Cardinality({r \in Runs : Active(r) /\ ~cancelAsked[r]}) <= 1

=============================================================================
