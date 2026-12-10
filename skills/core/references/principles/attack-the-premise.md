# Attack the premise

When two fixes have failed the same check, the thing they both assumed is the likely fault. Do
not try a third fix on the same assumption.

- Write the premise down: the one sentence every failed fix took for granted.
- Test it before the next fix. Find something you can run or read that would come out
  differently if the premise were false, and do it.
- Compare the failures, not only how bad they are. What do the failing cases share that the
  passing ones do not?
- If the premise is false, start again from what the failures share. Do not add a guard that
  cleans up after the wrong premise.

The sign that you skipped this: a third commit that tweaks the same line, timeout or retry as the
two before it.
