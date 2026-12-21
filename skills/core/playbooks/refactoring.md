# Refactoring

The structure changes, and the behavior does not. A refactoring that changes behavior is a
feature or a bug fix, so split that part out.

1. Before you move anything, make sure that tests cover what the code does now. Where there are
   none, write them first. These tests are the pin, and type checks and lint are not a pin.
2. Write down the layout, types and calls that you would build today. The target must remove
   branches, states or layers. If it only moves them, stop.
3. Remove dead code, wrappers with one caller and unused options before you add the new shape.
4. Move the code in small steps, and keep the pin green after each one.
5. When you replace an API, move every caller and delete the old API in the same change. Search
   strings and docs too, because renames miss them.
6. Make sure that the pin passes and that the project's tests pass. For a large move, compare the
   old and the new output on the same inputs.
7. Check that the code is easier to read: fewer layers, branches or lines. If it is not, revert.

**Report:** what changed shape, the pin that you held it to, the proof, and what got simpler.
