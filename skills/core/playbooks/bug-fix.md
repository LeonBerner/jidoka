# Bug fix

Every line you ship traces to evidence about this bug. A change that "might help" does not ship.

1. **Reproduce it.** Make the bug happen on the surface where someone reported it: the test,
   the command, the request. If it will not reproduce, narrow the conditions or add logging until it
   does. Write down the exact steps and the wrong output.
2. **Find the cause.** List the explanations that fit, then rule them out with evidence until one
   is left. Read the real state as the code runs. Do not guess it. See
   [Fix root causes](../references/principles/fix-root-causes.md). If earlier fixes for this bug
   failed, see [Attack the premise](../references/principles/attack-the-premise.md) first.
3. **Write the failing check.** Write a test or script that fails for the reason you found. Run
   it and keep the failing output. See [Show the check fails](../references/principles/show-the-check-fails.md).
4. **Fix it at the cause.** Make the smallest change that the evidence supports. Fix every other
   place with the same fault.
5. **Prove it.** Show that the check from step 3 passes, and that the steps from step 1 now give
   the right output. Run the project's tests.
6. **Commit in order.** Commit the failing check first, then the fix, so that the history shows
   both.

**Report:** what was broken, the cause and its evidence, the fix, and the check's output before
and after.
