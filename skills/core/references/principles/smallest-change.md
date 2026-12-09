# Smallest change

Make the smallest change that solves the problem. A shorter diff is easier to review, to trust
and to revert.

- Add no layer, option, flag or helper that the task does not need now. A helper with one caller
  is a layer to read, not a saving.
- Keep each decision in one place. When two places make the same choice, make it once and pass
  the result.
- Delete before you add. Dead code and unused options removed first leave less to work around.
- Leave out compatibility paths, aliases and deprecations unless the project says it has users
  who need them.

The sign that you skipped this: the diff touches files the task never mentions, or adds a
parameter only one caller passes.
