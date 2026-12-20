# End each step in a check

Cut the work into small steps. Each one starts from a state that passes, makes one change and
ends in a check you run. Start the next step only when that check passes.

- A step's check is a command: a test, a build, a script that compares output. "Looks right" is
  not a check.
- Run the check after each step, even when a tool made the edits.
- Order the steps so the history proves itself: the failing test before the fix, the deletion
  before the new shape, the baseline before the change.
- Commit each passing step on its own, so that someone can review or revert any one alone.
