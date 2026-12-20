# Smallest change

Make the smallest change that solves the problem. A shorter diff is easier to review, to trust
and to revert. Be small in what you write, never in what you read.

First, read the code that your change touches. Then, before you write new code, check these in
order, and act on the first that holds:

1. If the task does not need the code, leave it out, and record that you did.
2. If the repository already has it, use it the way the code around it does. It can be a helper,
   a component or a pattern.
3. If the standard library or the platform does it, use that.
4. If a dependency that the project already has does it, use the dependency. Never add a
   dependency for a few lines.
5. If none of these holds, write the least code that does the whole job.

Keep to these rules as you write:

- Add no layer, option, flag or helper that the task does not need now. A helper with one caller
  is a layer to read, not a saving.
- Keep each decision in one place. When two places make the same choice, make it once and pass
  the result.
- Delete before you add. When you remove dead code and unused options first, less is left to
  work around.
- Leave out compatibility paths, aliases and deprecations, unless the project says that it has
  users who need them.

You skipped this principle if the diff touches files that the task never mentions. Other signs
are a parameter that only one caller passes, and a helper that the repository already has.
