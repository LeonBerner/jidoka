# Performance

Every change ships with a number that proves it. The code tells you where to look. Only a
measurement tells you what is slow.

1. **Name the number.** Say what gets faster, smaller or cheaper, on which input, and the target.
   Without a target, the goal is a clear win on a workload someone runs.
2. **Measure a baseline.** Run the real workload, or a benchmark that does the same work, several
   times on the same machine. Keep the command and its output. Find what limits the number
   before you change anything: a profile, a trace or a count of calls. See
   [Back every claim](../references/principles/back-every-claim.md).
3. **Pick the cheapest fix that meets the target.** Try these in order, and stop at the first
   that is enough:
   1. Stop doing work whose result nothing uses.
   2. Do it once and reuse the result.
   3. Do less of it.
   4. Do it later, or only when it is needed.
   5. Do it in parallel.
   6. Make each unit of it cheaper.
4. **Change one thing at a time.** Measure after each change, the same way as the baseline. Keep a
   change only when it moves the number. Revert the rest. See
   [End each step in a check](../references/principles/end-each-step-in-a-check.md).
5. **Check it still works.** Make sure the project's tests pass, and that the output on the
   workload is the same as before.
6. **Explain the result.** Say why the number moved. If the gain is larger than the work you
   removed, you measured something else, such as a warm cache or a smaller input.

**Report:** the workload, the baseline and the final number with how you measured them, what
limited it, the change, and what you tried that did not help.
