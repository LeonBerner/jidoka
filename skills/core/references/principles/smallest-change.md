# Smallest change

Make the smallest change that solves the problem. A shorter diff is easier to review, to trust
and to revert.

First, read the code that your change touches. Be small in what you write, never in what you read.
Then, before you write new code, take the first of these that holds:

1. The task does not need it. Leave it out, and record that you did.
2. The repository already has it: a helper, a component or a pattern. Use it the way the code
   around it does.
3. The standard library or the platform does it.
4. A dependency the project already has does it. Never add a dependency for a few lines.
5. None of these: write the least code that does the whole job.

- Add no layer, option, flag or helper that the task does not need now. A helper with one caller
  is a layer to read, not a saving.
- Keep each decision in one place. When two places make the same choice, make it once and pass
  the result.
- Delete before you add. When you remove dead code and unused options first, less is left to
  work around.
- Leave out compatibility paths, aliases and deprecations unless the project says it has users
  who need them.

The sign that you skipped this: the diff touches files the task never mentions, adds a
parameter only one caller passes, or adds a helper the repository already has.
