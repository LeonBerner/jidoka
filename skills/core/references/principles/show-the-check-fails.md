# Show the check fails

A check you have never seen fail proves nothing. It may test the wrong thing, or nothing at all.

- Watch every new test or check fail first: before the fix exists, or against a copy of the code
  that you broke on purpose. Keep the failing output.
- A check must match the code it guards. When the code changes, change the check in the same
  change, and show it still fails on the broken version.
- Assert what a user of the code can observe: its output, its errors, its effects. A test that
  breaks when only the internals move is a test of the implementation.
- Never weaken a check to make it pass. A failing check is either right, and the code is wrong,
  or wrong, and you fix the check with a reason.
