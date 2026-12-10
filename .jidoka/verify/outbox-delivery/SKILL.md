---
name: outbox-delivery
description: Use when changing how outbox rows are written, claimed, sent, marked, retried or dropped, or how many processes run the outbox worker.
tool: tlc
command: scripts/tlc.sh .jidoka/verify/outbox-delivery/OutboxDelivery.tla
covers:
  - internal/engine/outbox.go
  - internal/engine/tracker_outbox.go#Engine.sendTracker
  - internal/jobs/store/outbox.go
  - internal/jobs/store/transition.go#Store.record
  - internal/jobs/store/intake.go#Store.CreateJob
  - internal/jobs/store/queries/shared.sql
sync_commit: 157cfaba26930c237d54b9b7ac3924229c4aff55
---

# Outbox delivery

`OutboxDelivery.tla` models how the jobs store writes outbox rows and how the outbox worker
claims, sends, marks, retries and drops them. `OutboxDelivery.cfg` runs it with two workers that
run at once, as the old and the new leader can during a handover, and with three tracker rows.
Row 1 belongs to job A, and rows 2 and 3 to job B. TLC checks every reachable state and every fair
behavior. It finds 5,462 distinct states in under 10 seconds, and `scripts/tlc.sh` fails if any
action never ran.

A failure prints the shortest behavior that breaks a property. Retell it in the code's terms. If
the code can take every step of it, the code has a bug. If a step has no counterpart in the code,
the model is wrong, and the list of departures below is the first place to look. A change that
means to alter delivery changes the model in the same diff. Move `sync_commit` forward only after you confirm that the model describes the code at
the new commit.

## Properties

- **A committed row is sent at least once.** Every row written in a committed transaction ends
  delivered, after its target got it at least once, or dropped as a permanent failure
  (`EveryCommittedRowEnds`, `DeliveredMeansSent`). A crash between a send and its mark leaves the
  row claimed until `deliveryHold` runs out, and the next claim sends it again. `record` and
  `CreateJob` write a row in the transaction of the event that owes it. So a row exists exactly
  when that event committed, and a rolled-back transaction leaves no row (`RowIffCommitted`).
  Harm if broken: a trigger, a webhook or a tracker update is lost without a trace.
- **Each job's tracker rows go out in order.** A tracker row is sent only once every earlier
  tracker row of its job is delivered or dropped (`TrackerRowsInOrder`), and never once a later
  row of its job reached the tracker (`NoLateTrackerRow`). `ClaimOutbox` leaves a row alone while
  an earlier row of its job and kind has no `delivered_at`. A dropped row counts as done, because
  `DropOutbox` sets `delivered_at`. The job's next row goes out after it, and the tracker never
  hears the dropped milestone. A send that outlasts its claim would break the order too, which the
  third property rules out. Harm if broken: a tracker hears that a job merged before it hears that
  the job started, and moves the issue back to In Progress.
- **Only one worker holds a row at a time.** A worker holds a row from `ClaimDeliveries` until it
  marks, retries or drops the row, leaves it to the next claim, or stops (`OneHolder`).
  `ClaimOutbox` takes a row only after its `next_attempt_at` has passed, and repeats that condition
  on the update, so it never takes a row whose claim stands (`OneClaimStands`). A claim stands
  until its `deliveryHold` runs out, so `deliverRows` sends a row only while the claim has more
  than `deliveryTimeout` left, plus `recordMargin` for the write after the send. It leaves the rest
  of the page to the next claim. Harm if broken: two workers send one row at once, so a comment is
  posted twice and a tracker can hear a job's milestones out of order.

`deliveryTimeout` bounds one send, not a page. Without the check in `deliverRows`, a later row of a
page is sent after its hold ran out, and TLC finds this with two workers and no crash (#248):

1. W1 claims rows 1 and 2 at 0:00, which holds both until 2:00.
2. Row 1's send runs its full minute and fails.
3. Row 2's send starts just after 1:00 and can run until just after 2:00.
4. At 2:00 both rows are due again, and W2 claims them while W1 still sends row 2.

The same late send breaks `NoLateTrackerRow`. If W2 then delivers rows 2 and 3 of job B, W1's
send of row 2 can still reach the tracker after row 3. In `internal/engine`,
`TestARowIsSentOnlyWhileItsClaimOutlastsTheSend` runs steps 1 and 2 on the real store and checks
that row 2 waits for the next claim.

## Where the model departs from the code

- **Time is abstract.** A tick stands for a minute. `Hold` is 2 ticks and `Timeout` is 1, the
  ratio of `deliveryHold` to `deliveryTimeout`. A worker's steps other than a send take no time,
  so time waits while it claims, writes a row or moves to its next row. A send takes up to
  `Timeout`, and starts only while the claim has more than `Timeout` left. The code also keeps
  `recordMargin` (10 seconds) for the write after the send. The model does not need it, because
  its writes take no time. A run with `Hold` 4 and `Timeout` 2 finds the same results.
- **The retry backoff is any wait from 0 to `Hold` ticks.** `retryAfter` waits 1 second, and the
  wait doubles up to an hour. A wait under a tick is 0, and a longer wait only delays the row.
- **One clock.** Every process reads the same time. The claim compares `next_attempt_at` with the
  clock of the process that claims, so clock skew between processes shortens the hold by the skew.
- **No process pauses.** A process can stop in the middle of a pass for longer than the hold, as a
  VM or a laptop does when it sleeps. When it wakes, it can send a row that another worker holds,
  whatever the timeout. No hold that is kept by time covers that case. Writes that check the claim
  limit the harm: see the next item.
- **A worker writes only under its own claim, and the model never needs that.** `RetryDelivery`
  and `DropDelivery` write only while the row's `next_attempt_at` is still the deadline of the
  worker's claim (`claimer` in the model), so a worker that is late anyway cannot cut short the
  claim of the worker that took the row next. With the check in `deliverRows`, TLC finds that a
  worker that settles a row always still has its claim, so this condition changes no step of the
  model, and no mutant can show it. It guards what the model leaves out, a pause, clock skew or a
  write slower than `recordMargin`. `TestALateRetryOrDropLeavesTheNextClaimStanding` in
  `internal/jobs/store` checks it.
- **Senders honor their context.** A send ends by `deliveryTimeout`. A sender that ignores its
  context can outlast any hold.
- **Two workers.** Each worker is one process's pass for the tracker kind, and both may run at any
  time. That is the worst case of a handover. In a clean handover, the old leader cancels its
  workers 5 seconds before its lease runs out, and only one worker runs. One process runs one
  pass of a kind at a time (`runDeliveries`), so two workers are two processes.
- **One kind, tracker.** A pass claims only its own kind, so kinds never share a row. The other
  kinds take the same path without the order condition, which only removes a reason to wait.
  Their pages share one hold in the same way.
- **Three rows, and a page of every claimable row.** One row of job A and two rows of job B give a
  page of two rows, and a job with an earlier and a later row. A page never reaches
  `deliveryPage` (50).
- **One row per transaction.** A transaction that writes several rows commits all of them or
  none, and the database guarantees that. The rows of one job commit in id order, because every
  write of a job holds the job's row.
- **The claim is one atomic step.** On PostgreSQL, the update in `ClaimOutbox` checks
  `next_attempt_at` again after it gets a row's lock, and the order condition only ever turns
  true. So an atomic claim matches both databases.
- **A worker may start a pass whenever it is idle.** That covers the tick, the wake from
  `OnChange`, and the next claim after a clean page in `deliverKind`.
- **A failed send never reached the target.** A send that reached the target and lost the answer
  is a success followed by a stop before the mark, which the model has.
- **A crash and a step-down are one action, taken at most once.** Either one drops the worker's
  page without a write, as a context that ends does in `deliverRows`. One stop is enough to stop
  between a send and its mark. A run that allows two stops finds the same results.
- **Fairness.** A worker's claim, its next send and the end of a pass that leaves the rest of its
  page are weakly fair, because its loop runs every tick and goes on at once. Delivery is strongly fair, because no target fails forever. A target
  that never accepts a row holds it forever, retried every hour, and the code accepts that. A tick
  is strongly fair, because time always passes again.
- **What the model leaves out.** Payloads, keys and `ON CONFLICT` on insert, `attempts` and
  `last_error`, a kind with no sender (its rows wait untouched), deleting a job (which deletes its
  rows), and what a target does with a repeat.

## Done when

- [x] CI runs it. The Formal checks job runs `just verify-mutants`, which runs the command above
  and then each mutant.
- [x] It fails on a deliberately broken model. Each patch in `mutants/` breaks one property the
  way a code bug would. `just verify-mutants outbox-delivery` applies each one to a copy of the
  tree and expects TLC to fail on that property:
  - `mutants/mark-before-send.patch`: `deliverRows` marks a row delivered before it sends it.
    Caught by "Invariant DeliveredMeansSent is violated" (a committed row is sent at least once).
  - `mutants/row-outlives-its-rollback.patch`: the row is written in a transaction of its own,
    before the event's. Caught by "Invariant RowIffCommitted is violated" (a committed row is
    sent at least once).
  - `mutants/dropped-row-blocks-its-job.patch`: the order condition waits for an earlier row to
    be delivered without an error, so a dropped row holds back its job. Caught by "Temporal
    properties were violated", which is `EveryCommittedRowEnds`, the one temporal property (a
    committed row is sent at least once).
  - `mutants/claim-ignores-order.patch`: `ClaimOutbox` drops its order condition. Caught by
    "Invariant TrackerRowsInOrder is violated" (each job's tracker rows go out in order).
  - `mutants/claim-without-hold.patch`: `ClaimOutbox` does not move `next_attempt_at` out. Caught
    by "Invariant OneClaimStands is violated" (only one worker holds a row at a time).
  - `mutants/send-without-margin.patch`: `deliverRows` sends a row while its claim has just
    `deliveryTimeout` left, so the claim can run out before the write after the send. Caught by
    "Invariant OneHolder is violated" (only one worker holds a row at a time).
- [x] The code meets the issue's third property (#248). `deliverRows` sends a row only while its
  claim outlasts the send, and `OutboxDelivery.cfg` checks `OneHolder` and `NoLateTrackerRow`.
