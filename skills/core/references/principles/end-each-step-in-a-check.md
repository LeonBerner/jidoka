# End each step in a check

Cut the work into small steps. Each step starts from a state that passes, makes one change, and
ends in a check that you run. Start the next step only when that check passes.

- Make each step's check a command: a test, a build, or a script that compares output. "Looks
  right" is not a check.
- Run the check after each step, even when a tool made the edits.
- Order the steps so that the history proves itself. Put the failing test before the fix, the
  deletion before the new shape, and the baseline before the change.
- Commit each passing step on its own, so that someone can review or revert any one alone.
