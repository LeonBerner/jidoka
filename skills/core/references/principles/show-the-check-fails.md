# Show the check fails

A check that you have never seen fail proves nothing. It may test the wrong thing, or nothing at
all.

- Watch every new test or check fail first: before the fix exists, or against a copy of the code
  that you broke on purpose. Keep the failing output.
- Make a check match the code that it guards. When the code changes, change the check in the same
  change, and show that it still fails on the broken version.
- Assert what a user of the code can observe: its output, its errors and its effects. A test that
  breaks when only the internals move is a test of the implementation.
- Never weaken a check to make it pass. If a failing check is right, the code is wrong. If the
  check is wrong, fix the check and give the reason.
