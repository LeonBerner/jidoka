# Formal verification

A test covers the cases that someone wrote down. A formal check covers every case in a stated
scope: every input up to a bound, or every order of steps in a model. Use this playbook to write a
check, or to bring one back in line with the code.

## Never weaken a check

Do not weaken a check to make it pass. This rule covers the property and everything that it rests
on. That is the helper definitions, the constants and bounds, the command that runs the check, and
the cases that it skips.

- If the check is right and the code breaks it, the counterexample is a finding. Report it and
  leave the code alone, because the fix is a bug fix of its own.
- If the check is wrong about the code, stop. Write the counterexample, and propose the smallest
  change to the check with its reason. A person decides.

## A new check

1. Choose a property: a promise that the code makes. Pick one where a break hurts users and tests
   rarely reach the case that breaks it. Write the property in one sentence and the harm in another.
2. Check the real code with a bounded search over every input or sequence of calls up to a bound.
   The search calls the real function. Write a separate model, such as TLA+, only for concurrency
   that you cannot check in the code directly.
3. If you write a model, name in each part of it the code that the part stands for. Keep a short
   list of where the model departs from the code.
4. Search for a counterexample with a small bound before you spend effort on a proof. A false
   property usually fails fast.
5. For each property, show a reached state that meets its premise. If no reachable state meets
   the premise, the property passes and proves nothing.
   - In a model, the checker's coverage must show every action taken at least once.
   - In a bounded search, at least one generated sequence must reach the state that the property
     constrains.
6. Run the check against a broken version of the code, and keep the failing output. A real past
   fix from the history, applied in reverse, is better than an invented bug.
7. Note which commit you used. See
   [Show the check fails](../references/principles/show-the-check-fails.md).
8. Write down what the check covers, and keep it in the project's checks folder:
   - the files and functions that it checks
   - the bounds and assumptions
   - the one command that runs it
   - the commit at which you last confirmed that it matches the code.
9. Run the command from a clean checkout. The check is done when the command passes, and your own
   account of the check does not count.

## An existing check

1. Run the check as it is, before you change anything, and keep the result.
2. Read every change to the code that it covers since its recorded commit. That includes code that
   moved or got a new name, and new code that touches the state that it guards.
3. Change the model or the search so that it describes the code as it is now. Update from the
   code, not from the result.
4. Change the property only when the code's promise changed on purpose. Cite the evidence: a test,
   a doc or the commit.
5. If the check fails, replay the counterexample against the real code. If a step cannot happen
   there, the check is wrong, and otherwise it is a bug that [the rule](#never-weaken-a-check)
   covers.
6. Show that the check still fails on broken code.
7. Move its recorded commit forward.

**Report:**

- the property and its harm
- the tool and why
- the bounds
- the premises that you showed the check reaches
- the broken version that it caught, and its commit
- the command
- what it does not cover.
