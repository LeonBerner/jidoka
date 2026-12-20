# Formal verification

A test covers the cases someone wrote down. A formal check covers every case in a stated scope:
every input up to a bound, or every order of steps in a model. Use this playbook to write a check
or to bring one back in line with the code.

**Never weaken a check to make it pass.** That rule covers the property and everything it rests
on. That is the helper definitions, constants and bounds, the command that runs it, and the cases
it skips. If the check is right and the code breaks it, the counterexample is a finding. Report it
and leave the code alone, because the fix is a bug fix of its own. If the check is wrong about the
code, stop. Write the counterexample, and propose the smallest change to the check with its
reason. A person decides.

## A new check

1. **Pick the property.** Choose a promise the code makes, where a break hurts users and tests
   rarely reach the case that breaks it. Write the property in one sentence and the harm in
   another.
2. **Check the real code.** First choose a bounded search that calls the real function, over every
   input or sequence of calls up to a bound. Write a separate model, such as TLA+, only for
   concurrency that you cannot check in the code directly. Each part of a model names the code it
   stands for. Keep a short list of where the model departs from the code.
3. **Try to break it first.** Search for a counterexample with a small bound before you spend
   effort on a proof. A false property usually fails fast.
4. **Show each premise is reached.** If no reachable state meets a property's premise, the
   property passes and proves nothing. For each property, show a reached state that meets its premise. In a
   model, the checker's coverage must show every action taken at least once. In a bounded
   search, at least one generated sequence must reach the state the property constrains.
5. **Show it fails on broken code.** Run the check against a broken version of the code and
   keep the failing output. A real past fix from the history, applied in reverse, is better
   than an invented bug. Note which commit you used. See
   [Show the check fails](../references/principles/show-the-check-fails.md).
6. **Record what it covers.** Write down these things, and keep them in the project's checks
   folder:
   - the files and functions that it checks
   - the bounds and assumptions
   - the one command that runs it
   - the commit at which you last confirmed that it matches the code
7. **Run the command.** The check is done when its command passes from a clean checkout. Your
   own account of the check does not count.

## An existing check

1. **Run it as it is,** before you change anything, and keep the result.
2. **Read every change to the code it covers** since its recorded commit. That includes code
   that moved or got a new name, and new code that touches the state it guards.
3. **Update from the code, not from the result.** Change the model or search so that it describes
   the code as it is now. Change the property only when the code's promise changed on purpose,
   and cite the evidence: a test, a doc or the commit.
4. **Judge a failure.** Replay the counterexample against the real code. If a step cannot
   happen there, the check is wrong. Otherwise it is a bug, and the rule above applies.
5. **Show it still fails on broken code,** then move its recorded commit forward.

**Report:**

- the property and its harm
- the tool and why
- the bounds
- the premises that you showed are reached
- the broken version it caught, and its commit
- the command
- what it does not cover
