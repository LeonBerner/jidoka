# Refactoring

The structure changes. The behavior does not. A refactoring that changes behavior is a feature or
a bug fix: split that part out.

1. **Pin the behavior.** Before you move anything, have tests that cover what the code does now.
   Where there are none, write them first. Type checks and lint are not a pin.
2. **Name the target.** Write down the layout, types and calls you would build today. It must
   remove branches, states or layers. If it only moves them, stop.
3. **Delete first.** Remove dead code, one-caller wrappers and unused options before you add the
   new shape.
4. **Move in small steps.** Keep the pin green after each one. When you replace an API, move every
   caller and delete the old one in the same change. Search strings and docs too, because renames
   miss them.
5. **Prove nothing changed.** Make sure the pin passes and the project's tests pass. For a large move,
   compare the old and new output on the same inputs.
6. **Check it was worth it.** The code must be easier to read: fewer layers, branches or lines.
   If it is not, revert.

**Report:** what changed shape, the pin you held it to, the proof, and what got simpler.
