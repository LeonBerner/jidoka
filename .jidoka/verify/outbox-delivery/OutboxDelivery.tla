--------------------------- MODULE OutboxDelivery ---------------------------
(***************************************************************************)
(* How Jidoka delivers its outbox. The jobs store writes a row in the      *)
(* transaction of the event that owes it (record and writeOutbox in        *)
(* internal/jobs/store). The outbox worker in internal/engine/outbox.go    *)
(* claims due rows of a kind in one conditional update that moves their    *)
(* next_attempt_at out by deliveryHold, sends them one at a time, each     *)
(* within deliveryTimeout and only while the claim outlasts the send, and  *)
(* marks, retries or drops each one. Only the leader runs the worker, but  *)
(* during a handover the old leader and the new one may both run it, so   *)
(* the model has two workers that run at once. It checks the tracker      *)
(* kind, whose rows of one job go in order. SKILL.md lists where the model *)
(* departs from the code.                                                  *)
(***************************************************************************)
EXTENDS Naturals

CONSTANTS
    Workers,    \* the processes that may run the outbox worker at once
    Hold,       \* deliveryHold, in ticks
    Timeout,    \* deliveryTimeout, in ticks
    MaxCrashes  \* how many times in all a worker may stop while it holds rows

ASSUME Hold \in Nat /\ Timeout \in Nat /\ 0 < Timeout /\ Timeout < Hold
ASSUME MaxCrashes \in Nat

\* Three tracker rows, in the order of their ids: one of job A, then two of job B.
Rows == 1..3
JobOf == <<"A", "B", "B">>

\* A row's place in the outbox table. "unwritten" and "rolledback" mean there is
\* no row: the transaction that owes it has not ended, or it rolled back. A row
\* that is "delivered" or "dropped" has delivered_at set.
Status == {"unwritten", "rolledback", "pending", "delivered", "dropped"}
Exists == {"pending", "delivered", "dropped"}
Settled == {"delivered", "dropped"}

\* No worker's claim wrote the row's next_attempt_at.
NoClaim == "none"

VARIABLES
    committed,  \* committed[r]: the event that owes row r committed
    row,        \* row[r]: the row in the outbox table, one of Status
    due,        \* due[r]: ticks until the row's next_attempt_at, 0 when it is due
    claimer,    \* claimer[r]: the worker whose claim wrote next_attempt_at, or NoClaim
    sent,       \* sent[r]: the target received row r at least once
    phase,      \* phase[w]: "idle" between passes, "next" before a send, "sending" during one
    held,       \* held[w]: the rows w claimed and has not yet settled
    holdLeft,   \* holdLeft[w]: ticks until the hold of w's claim runs out
    elapsed,    \* elapsed[w]: ticks the send in flight has taken
    stands,     \* stands[w]: the rows on which w's claim still stands
    crashes     \* how many times a worker stopped while it held rows

vars == <<committed, row, due, claimer, sent, phase, held, holdLeft, elapsed, stands, crashes>>

Min(S) == CHOOSE x \in S : \A y \in S : x <= y

\* The rows of r's job that come before it, and after it.
Earlier(r) == {e \in Rows : e < r /\ JobOf[e] = JobOf[r]}
Later(r) == {l \in Rows : l > r /\ JobOf[l] = JobOf[r]}

\* A worker sends the rows it claimed in id order (ClaimDeliveries sorts them).
Current(w) == Min(held[w])

\* The rows ClaimOutbox takes: due, not delivered, and, for a kind sent in
\* order, with no earlier row of the job that is not delivered.
Claimable == {r \in Rows : /\ row[r] = "pending"
                           /\ due[r] = 0
                           /\ \A e \in Earlier(r) : row[e] # "pending"}

TypeOK ==
    /\ committed \in [Rows -> BOOLEAN]
    /\ row \in [Rows -> Status]
    /\ due \in [Rows -> 0..Hold]
    /\ claimer \in [Rows -> Workers \cup {NoClaim}]
    /\ sent \in [Rows -> BOOLEAN]
    /\ phase \in [Workers -> {"idle", "next", "sending"}]
    /\ held \in [Workers -> SUBSET Rows]
    /\ holdLeft \in [Workers -> 0..Hold]
    /\ elapsed \in [Workers -> 0..Timeout]
    /\ stands \in [Workers -> SUBSET Rows]
    /\ crashes \in 0..MaxCrashes

Init ==
    /\ committed = [r \in Rows |-> FALSE]
    /\ row = [r \in Rows |-> "unwritten"]
    /\ due = [r \in Rows |-> 0]
    /\ claimer = [r \in Rows |-> NoClaim]
    /\ sent = [r \in Rows |-> FALSE]
    /\ phase = [w \in Workers |-> "idle"]
    /\ held = [w \in Workers |-> {}]
    /\ holdLeft = [w \in Workers |-> 0]
    /\ elapsed = [w \in Workers |-> 0]
    /\ stands = [w \in Workers |-> {}]
    /\ crashes = 0

(***************************************************************************)
(* The jobs store. record writes the rows an event owes after it appends  *)
(* the event, in the same transaction. Every write of a job holds the     *)
(* job's row, so the rows of one job commit in the order of their ids.    *)
(***************************************************************************)
Commit(r) ==
    /\ row[r] = "unwritten"
    /\ \A e \in Earlier(r) : row[e] # "unwritten"
    /\ committed' = [committed EXCEPT ![r] = TRUE]
    /\ row' = [row EXCEPT ![r] = "pending"]
    /\ UNCHANGED <<due, claimer, sent, phase, held, holdLeft, elapsed, stands, crashes>>

\* The event's transaction rolls back, and takes the row with it.
RollBack(r) ==
    /\ row[r] = "unwritten"
    /\ \A e \in Earlier(r) : row[e] # "unwritten"
    /\ row' = [row EXCEPT ![r] = "rolledback"]
    /\ UNCHANGED <<committed, due, claimer, sent, phase, held, holdLeft, elapsed, stands, crashes>>

(***************************************************************************)
(* The outbox worker, deliverKind and deliverRows. A pass claims every    *)
(* claimable row (a page of deliveryPage is more than the model has), and *)
(* each claimed row is not due again before now+deliveryHold.             *)
(***************************************************************************)
Claim(w) ==
    /\ phase[w] = "idle"
    /\ Claimable # {}
    /\ due' = [r \in Rows |-> IF r \in Claimable THEN Hold ELSE due[r]]
    /\ claimer' = [r \in Rows |-> IF r \in Claimable THEN w ELSE claimer[r]]
    /\ held' = [held EXCEPT ![w] = Claimable]
    /\ holdLeft' = [holdLeft EXCEPT ![w] = Hold]
    /\ stands' = [stands EXCEPT ![w] = Claimable]
    /\ phase' = [phase EXCEPT ![w] = "next"]
    /\ UNCHANGED <<committed, row, sent, elapsed, crashes>>

\* deliverRows starts the send of the next row, with a context that ends after
\* deliveryTimeout, only while the claim has more than deliveryTimeout left. So
\* the send and the write after it end before the claim runs out.
Send(w) ==
    /\ phase[w] = "next"
    /\ holdLeft[w] > Timeout
    /\ phase' = [phase EXCEPT ![w] = "sending"]
    /\ UNCHANGED <<committed, row, due, claimer, sent, held, holdLeft, elapsed, stands, crashes>>

\* Otherwise deliverRows ends the pass, and leaves the rest of the page to the
\* next claim after the hold, without a write.
LeaveRest(w) ==
    /\ phase[w] = "next"
    /\ holdLeft[w] <= Timeout
    /\ phase' = [phase EXCEPT ![w] = "idle"]
    /\ held' = [held EXCEPT ![w] = {}]
    /\ holdLeft' = [holdLeft EXCEPT ![w] = 0]
    /\ stands' = [stands EXCEPT ![w] = {}]
    /\ UNCHANGED <<committed, row, due, claimer, sent, elapsed, crashes>>

(***************************************************************************)
(* A send ends, and the worker records how: MarkDelivered, RetryDelivery  *)
(* with the backoff of retryAfter, or DropDelivery. Each updates the row  *)
(* only while delivered_at is null. RetryDelivery and DropDelivery also   *)
(* need next_attempt_at to be the worker's own claim. A write to the row  *)
(* ends every claim on it. Then the worker goes on to its next row, or    *)
(* ends its pass.                                                          *)
(***************************************************************************)
Settle(w, r, status, wait) ==
    LET writes == row[r] = "pending" /\ (status = "delivered" \/ claimer[r] = w)
        left == held[w] \ {r}
    IN  /\ row' = [row EXCEPT ![r] = IF writes THEN status ELSE @]
        /\ due' = [due EXCEPT ![r] = IF writes THEN wait ELSE @]
        /\ claimer' = [claimer EXCEPT ![r] = IF writes THEN NoClaim ELSE @]
        /\ held' = [held EXCEPT ![w] = left]
        /\ stands' = [v \in Workers |->
                        IF v = w \/ writes THEN stands[v] \ {r} ELSE stands[v]]
        /\ phase' = [phase EXCEPT ![w] = IF left = {} THEN "idle" ELSE "next"]
        /\ holdLeft' = [holdLeft EXCEPT ![w] = IF left = {} THEN 0 ELSE @]
        /\ elapsed' = [elapsed EXCEPT ![w] = 0]

\* The send reaches the target, and the worker marks the row delivered.
Deliver(w) ==
    /\ phase[w] = "sending"
    /\ sent' = [sent EXCEPT ![Current(w)] = TRUE]
    /\ Settle(w, Current(w), "delivered", 0)
    /\ UNCHANGED <<committed, crashes>>

\* The send fails, or its deliveryTimeout runs out, and the target got nothing.
\* The row is due again after a backoff.
Retry(w) ==
    /\ phase[w] = "sending"
    /\ \E wait \in 0..Hold : Settle(w, Current(w), "pending", wait)
    /\ UNCHANGED <<committed, sent, crashes>>

\* The target refuses the row for good, and the worker drops it.
Drop(w) ==
    /\ phase[w] = "sending"
    /\ Settle(w, Current(w), "dropped", 0)
    /\ UNCHANGED <<committed, sent, crashes>>

\* The worker's process crashes, or its context ends because it steps down as
\* leader. A send in flight may have reached the target. The worker drops the
\* rows it holds without a write, and their claims run out after the hold. A
\* new process takes its place as an idle worker.
Stop(w) ==
    /\ phase[w] # "idle"
    /\ crashes < MaxCrashes
    /\ crashes' = crashes + 1
    /\ \E reached \in BOOLEAN :
        sent' = IF reached /\ phase[w] = "sending"
                THEN [sent EXCEPT ![Current(w)] = TRUE] ELSE sent
    /\ phase' = [phase EXCEPT ![w] = "idle"]
    /\ held' = [held EXCEPT ![w] = {}]
    /\ holdLeft' = [holdLeft EXCEPT ![w] = 0]
    /\ elapsed' = [elapsed EXCEPT ![w] = 0]
    /\ stands' = [stands EXCEPT ![w] = {}]
    /\ UNCHANGED <<committed, row, due, claimer>>

\* One tick passes. A worker takes no time between its steps, so time waits
\* for it, and a send lasts at most deliveryTimeout. A claim stands only while
\* its hold lasts.
Tick ==
    /\ \A w \in Workers :
        \/ phase[w] = "idle"
        \/ phase[w] = "sending" /\ elapsed[w] < Timeout
    /\ due' = [r \in Rows |-> IF due[r] > 0 THEN due[r] - 1 ELSE 0]
    /\ holdLeft' = [w \in Workers |-> IF holdLeft[w] > 0 THEN holdLeft[w] - 1 ELSE 0]
    /\ elapsed' = [w \in Workers |->
                     IF phase[w] = "sending" THEN elapsed[w] + 1 ELSE elapsed[w]]
    /\ stands' = [w \in Workers |-> IF holdLeft'[w] = 0 THEN {} ELSE stands[w]]
    /\ UNCHANGED <<committed, row, claimer, sent, phase, held, crashes>>

Next ==
    \/ \E r \in Rows : Commit(r) \/ RollBack(r)
    \/ \E w \in Workers :
        Claim(w) \/ Send(w) \/ LeaveRest(w) \/ Deliver(w) \/ Retry(w) \/ Drop(w) \/ Stop(w)
    \/ Tick

(***************************************************************************)
(* Fairness. The worker's loop runs a pass every tick and at every wake,  *)
(* and takes its next step at once, so its steps are weakly fair. No      *)
(* target fails forever, so a worker that keeps sending is eventually     *)
(* heard: delivery is strongly fair. Time always passes again, so a tick  *)
(* is strongly fair. Crashes are bounded by MaxCrashes.                   *)
(***************************************************************************)
Fairness ==
    /\ SF_vars(Tick)
    /\ \A w \in Workers :
        /\ WF_vars(Claim(w))
        /\ WF_vars(Send(w))
        /\ WF_vars(LeaveRest(w))
        /\ SF_vars(Deliver(w))

Spec == Init /\ [][Next]_vars /\ Fairness

(***************************************************************************)
(* A committed row is sent at least once.                                 *)
(***************************************************************************)

\* A row exists exactly when the event that owes it committed.
RowIffCommitted == \A r \in Rows : row[r] \in Exists <=> committed[r]

\* A row is marked delivered only after the target received it.
DeliveredMeansSent == \A r \in Rows : row[r] = "delivered" => sent[r]

\* Every committed row ends delivered or dropped.
EveryCommittedRowEnds == \A r \in Rows : committed[r] ~> row[r] \in Settled

(***************************************************************************)
(* Each job's tracker rows go out in order.                               *)
(***************************************************************************)

\* A row is sent only once every earlier row of its job is delivered or dropped.
TrackerRowsInOrder ==
    \A w \in Workers :
        phase[w] = "sending" =>
            \A e \in Earlier(Current(w)) : row[e] \in Exists => row[e] \in Settled

\* A row is never sent once a later row of its job reached the target.
NoLateTrackerRow ==
    \A w \in Workers :
        phase[w] = "sending" => \A l \in Later(Current(w)) : ~sent[l]

(***************************************************************************)
(* Only one worker claims a row.                                          *)
(***************************************************************************)

\* A claim stands from the claim until its hold runs out, its worker settles
\* the row, leaves it or stops, or another worker writes the row. At most one
\* claim on a row stands at a time.
OneClaimStands ==
    \A r \in Rows : \A v, w \in Workers :
        v # w => ~(r \in stands[v] /\ r \in stands[w])

\* No two workers hold a row at once. A worker holds a row from its claim until
\* it settles the row, leaves it to the next claim or stops.
OneHolder ==
    \A r \in Rows : \A v, w \in Workers :
        v # w => ~(r \in held[v] /\ r \in held[w])

=============================================================================
