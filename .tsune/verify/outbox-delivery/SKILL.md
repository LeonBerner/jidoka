---
name: outbox-delivery
description: Use when changing how outbox rows are written, claimed, sent, marked, retried or dropped, or how many processes run the outbox worker.
tool: tlc
command: scripts/tlc.sh .tsune/verify/outbox-delivery/OutboxDelivery.tla
covers:
  - internal/engine/outbox.go
  - internal/engine/tracker_outbox.go#Engine.sendTracker
  - internal/jobs/store/outbox.go
  - internal/jobs/record/outbox.go
  - internal/jobs/store/transition.go#Store.record
  - internal/jobs/store/intake.go#Store.CreateJob
  - internal/jobs/store/work.go#Store.OweComment
  - internal/jobs/store/queries/shared.sql
sync_commit: 74e829610c90ced634825546e18bfae82c4c3224
---

# Outbox delivery

`OutboxDelivery.tla` models how the jobs store writes outbox rows. It also models how the outbox
worker claims, sends, marks, retries and drops them. TLC checks every reachable state and every
fair behavior of the model. It finds 5,462 distinct states in under 10 seconds. `scripts/tlc.sh`
fails if any action never ran.

`OutboxDelivery.cfg` runs the model with three tracker rows and two workers that run at once. The
old and the new leader can run at once during a handover. Row 1 belongs to job A, and rows 2 and
3 belong to job B.

## Read a failure

A failure prints the shortest behavior that breaks a property.

1. Retell the behavior in the code's terms.
2. If the code can take every step of the behavior, fix the bug in the code.
3. If a step has no counterpart in the code, fix the model. Look first at
   [where the model departs from the code](#where-the-model-departs-from-the-code).

## Change delivery

1. Change the model in the same diff as the code that alters delivery.
2. Confirm that the model describes the code at the new commit.
3. Move `sync_commit` forward to that commit.

## Properties

Each property names the harm that a change does if it breaks the property.

### A committed row is sent at least once

Every row that a committed transaction wrote ends in one of two ways. It ends delivered, after its
target got it at least once. Or it ends dropped as a permanent failure (`EveryCommittedRowEnds`,
`DeliveredMeansSent`).

A crash between a send and its mark leaves the row claimed until `deliveryHold` runs out. Then
the next claim sends the row again.

`record` and `CreateJob` write a row in the transaction of the event that owes it. A row exists
exactly when that event committed, and a transaction that rolled back leaves no row
(`RowIffCommitted`). `OweComment` owes a comment that no event of the job owes, and writes its row
in a transaction of its own. The same rule holds for that transaction.

Harm if broken: Tsune loses a trigger, a webhook or a tracker update without a trace.

### Each job's tracker rows go out in order

A worker sends a tracker row only when every earlier tracker row of its job is delivered or
dropped (`TrackerRowsInOrder`). It never sends the row once a later row of its job reached the
tracker (`NoLateTrackerRow`).

`ClaimOutbox` leaves a row alone while an earlier row of its job and kind has no `delivered_at`. A
dropped row counts as done, because `DropOutbox` sets `delivered_at`. The job's next row goes out
after it, and the tracker never hears the dropped milestone.

A send that outlasts its claim would break the order too. The third property rules that out.

Harm if broken: a tracker hears that a job merged before it hears that the job started. The
tracker then moves the issue back to In Progress.

### Only one worker holds a row at a time

A worker holds a row from `ClaimDeliveries` on (`OneHolder`). It holds the row until it marks,
retries or drops the row, leaves the row to the next claim, or stops.

`ClaimOutbox` takes a row only once its `next_attempt_at` is in the past. It repeats that condition
on the update, so it never takes a row whose claim stands (`OneClaimStands`). A claim stands until
its `deliveryHold` runs out.

`deliverRows` sends a row only while the claim has more than `deliveryTimeout` left, plus
`recordMargin` for the write after the send. It leaves the rest of the page to the next claim.

Harm if broken: two workers send one row at once. A comment then appears twice, and a tracker can
hear a job's milestones out of order.

### The late send that the claim check prevents

`deliveryTimeout` bounds one send, not a page. Without the check in `deliverRows`, a worker sends a
later row of a page after its hold ran out. TLC finds this with two workers and no crash (#248):

| Time | What happens |
| --- | --- |
| 0:00 | W1 claims rows 1 and 2, which holds both until 2:00. |
| 0:00 to 1:00 | Row 1's send runs its full minute and fails. |
| Just after 1:00 | Row 2's send starts. It can run until just after 2:00. |
| 2:00 | Both rows are due again. W2 claims them while W1 still sends row 2. |

The same late send breaks `NoLateTrackerRow`. If W2 then delivers rows 2 and 3 of job B, W1's send
of row 2 can still reach the tracker after row 3.

In `internal/engine`, `TestARowIsSentOnlyWhileItsClaimOutlastsTheSend` runs the first two rows of
the table on the real store. It checks that row 2 waits for the next claim.

## Where the model departs from the code

### Time

- **Time is abstract.** A tick stands for a minute. `Hold` is 2 ticks and `Timeout` is 1, the
  ratio of `deliveryHold` to `deliveryTimeout`. A run with `Hold` 4 and `Timeout` 2 finds the same
  results.
- **Only a send takes time.** A worker's other steps take no time, so time waits while it claims,
  writes a row or moves to its next row. A send takes up to `Timeout`, and starts only while the
  claim has more than `Timeout` left. The code also keeps `recordMargin` (10 seconds) for the
  write after the send. The model does not need it, because its writes take no time.
- **The retry backoff is any wait from 0 to `Hold` ticks.** `retryAfter` waits 1 second, and the
  wait doubles up to an hour. A wait under a tick is 0, and a longer wait only delays the row.
- **One clock.** Every process reads the same time. The claim compares `next_attempt_at` with the
  clock of the process that claims. Clock skew between processes shortens the hold by the skew.
- **No process pauses.** A process can stop in the middle of a pass for longer than the hold, as a
  VM or a laptop does when it sleeps. When it wakes, it can send a row that another worker holds,
  whatever the timeout. No hold that time keeps covers that case. Writes that check the claim
  limit the harm, as the next section says.

### Writes and senders

- **A worker writes only under its own claim, and the model never needs that.** `RetryDelivery`
  and `DropDelivery` write only while the row's `next_attempt_at` is still the deadline of the
  worker's claim (`claimer` in the model). A worker that is late anyway cannot cut short the claim
  of the worker that took the row next.
- **The model cannot show that condition.** With the check in `deliverRows`, TLC finds that a
  worker that settles a row always still has its claim. The condition changes no step of the
  model, and no mutant can show it. It guards what the model leaves out: a pause, clock skew or a
  write slower than `recordMargin`. `TestALateRetryOrDropLeavesTheNextClaimStanding` in
  `internal/jobs/store` checks it.
- **Senders honor their context.** A send ends by `deliveryTimeout`. A sender that ignores its
  context can outlast any hold.
- **A failed send never reached the target.** A send can reach the target and lose the answer.
  That is a success and then a stop before the mark, and the model has that.
- **A dropped webhook row possibly reached its target.** A receiver that answers a post with 301, 302 or
  303 can take the message first. The worker drops the row, because another send could repeat the message
  without end. Webhook rows have no order, so no property of the model depends on this.

### Workers

- **Two workers.** Each worker is one process's pass for the tracker kind, and both can run at any
  time. That is the worst case of a handover. In a clean handover, the old leader cancels its
  workers 5 seconds before its lease runs out, and only one worker runs.
- **Two workers are two processes.** One process runs one pass of a kind at a time
  (`runDeliveries`).
- **A worker can start a pass whenever it is idle.** That covers the tick, the wake from
  `OnChange`, and the next claim after a clean page in `deliverKind`.
- **A crash and a step-down are one action, taken at most once.** Either one drops the worker's
  page without a write, as a context that ends does in `deliverRows`. One stop is enough to stop
  between a send and its mark. A run that allows two stops finds the same results.

### Rows and claims

- **One kind, tracker.** A pass claims only its own kind, so kinds never share a row. The other
  kinds take the same path without the order condition, which only removes a reason to wait.
  Their pages share one hold in the same way.
- **Three rows, and a page of every row that a worker can claim.** One row of job A and two rows of
  job B give a page of two rows. They also give a job with an earlier and a later row. A page never
  reaches `deliveryPage` (50).
- **One row per transaction.** A transaction that writes several rows commits all of them or none,
  and the database guarantees that. The tracker rows of one job commit in id order, because
  every write of a tracker row holds the job's row.
- **The claim is one atomic step.** On PostgreSQL, the update in `ClaimOutbox` checks
  `next_attempt_at` again after it gets a row's lock. The order condition only ever turns true. An
  atomic claim therefore matches both databases.

### Fairness

Three actions are weakly fair: a worker's claim, its next send, and the end of a pass that leaves
the rest of its page. They are weakly fair because the worker's loop runs every tick and goes on
at once.

Delivery is strongly fair, because no target fails forever. A target that never accepts a row
holds it forever, and the worker retries it every hour. The code accepts that. A tick is strongly
fair, because time always passes again.

### What the model leaves out

- payloads, keys and `ON CONFLICT` on insert
- `attempts` and `last_error`
- a kind with no sender (its rows wait untouched)
- deleting a job (which deletes its rows)
- what a target does with a repeat
