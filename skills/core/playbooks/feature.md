# Feature

You own the design. Settle the shape before you write the logic.

1. **Trace the code it touches.** Read the modules, their tests and their docs. Note what callers
   rely on.
2. **Name the data shape.** Write down the types, states and tables the feature needs before any
   logic. See [Model the domain](../references/principles/model-the-domain.md).
3. **Cut it into steps.** Each step is one change that ends in a check you can run. Do the step
   that unblocks the others first. See
   [End each step in a check](../references/principles/end-each-step-in-a-check.md).
4. **Build each step.** Make the smallest change that does the step. Add a test for each behavior a
   user can see, and watch it fail before the code that makes it pass. Commit when the check is
   green.
5. **Prove it.** Use the feature the way its user would: run the command, call the endpoint,
   open the page. Run the project's tests. See
   [Prove it works](../references/principles/prove-it-works.md).
6. **Record open choices.** Any choice a reviewer might make differently goes on record. See
   [Decide and record](../references/principles/decide-and-record.md).

**Report:** what you built, the data shape and why, how you proved it, and the open choices.
