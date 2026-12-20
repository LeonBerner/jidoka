# Feature

You own the design. Settle the shape before you write the logic.

1. Read the modules that the feature touches, with their tests and their docs. Note what callers
   rely on.
2. Write down the types, states and tables that the feature needs, before any logic. See
   [Model the domain](../references/principles/model-the-domain.md).
3. Cut the work into steps. Each step is one change that ends in a check that you can run. See
   [End each step in a check](../references/principles/end-each-step-in-a-check.md).
4. Do first the step that unblocks the others.
5. Build each step with the smallest change that does it. For each behavior that a user can see,
   add a test, and watch it fail before you write the code that makes it pass.
6. Commit each step when its check is green.
7. Use the feature the way its user would: run the command, call the endpoint or open the page.
   See [Prove it works](../references/principles/prove-it-works.md).
8. Run the project's tests.
9. Record each choice that a reviewer might make differently. See
   [Decide and record](../references/principles/decide-and-record.md).

**Report:** what you built, the data shape and why, how you proved it, and the open choices.
