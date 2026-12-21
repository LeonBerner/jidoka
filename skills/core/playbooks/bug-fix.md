# Bug fix

Every line that you ship traces to evidence about this bug. A change that "might help" does not
ship.

1. Make the bug happen on the surface where someone reported it: the test, the command or the
   request. If it will not reproduce, narrow the conditions or add logging until it does.
2. Write down the exact steps and the wrong output.
3. List the explanations that fit. If earlier fixes for this bug failed, read
   [Attack the premise](../references/principles/attack-the-premise.md) first.
4. Rule the explanations out with evidence until one is left. Read the real state as the code
   runs, and do not guess it. See [Fix root causes](../references/principles/fix-root-causes.md).
5. Write a test or a script that fails for the reason that you found.
6. Run it, and keep the failing output. See
   [Show the check fails](../references/principles/show-the-check-fails.md).
7. Fix the bug at its cause, with the smallest change that the evidence supports. Fix every other
   place that has the same fault.
8. Show that the check from step 5 passes, and that the steps from step 2 now give the right
   output.
9. Run the project's tests.
10. Commit the failing check first, then the fix, so that the history shows both.

**Report:** what was broken, the cause and its evidence, the fix, and the check's output before
and after.
