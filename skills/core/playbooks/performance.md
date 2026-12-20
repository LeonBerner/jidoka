# Performance

Every change ships with a number that proves it. The code tells you where to look. Only a
measurement tells you what is slow.

1. Say what gets faster, smaller or cheaper, on which input, and the target. Without a target,
   the goal is a clear win on a workload that someone runs.
2. Run the real workload, or a benchmark that does the same work, several times on the same
   machine. Keep the command and its output as the baseline.
3. Find what limits the number before you change anything: a profile, a trace or a count of
   calls. See [Back every claim](../references/principles/back-every-claim.md).
4. Pick the cheapest fix that meets the target from the [list of fixes](#fixes-from-cheapest).
   Try them in order, and stop at the first that is enough.
5. Change one thing, then measure the same way as the baseline. See
   [End each step in a check](../references/principles/end-each-step-in-a-check.md).
6. Keep a change only when it moves the number. Revert the rest.
7. Make sure that the project's tests pass, and that the output on the workload is the same as
   before.
8. Say why the number moved. If the gain is larger than the work that you removed, you measured
   something else. A warm cache or a smaller input can cause that.

**Report:** the workload, the baseline and the final number, with how you measured them. Then
say what limited the number, the change, and what you tried that did not help.

## Fixes, from cheapest

- Stop doing work whose result nothing uses.
- Do it once, and reuse the result.
- Do less of it.
- Do it later, or only when something needs it.
- Do it in parallel.
- Make each unit of it cheaper.
