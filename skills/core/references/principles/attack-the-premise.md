# Attack the premise

When two fixes have failed the same check, the thing that they both assumed is the likely fault.
Do not try a third fix on the same assumption.

- Write the premise down: the one sentence that every failed fix took for granted.
- Test the premise before the next fix. Find something that you can run or read that would come
  out differently if the premise were false, and do it.
- Compare what the failures are, not only how bad they are. Find what the failing cases share and
  the passing ones do not.
- If the premise is false, start again from what the failures share. Do not add a guard that
  cleans up after the wrong premise.

You skipped this principle if a third commit tweaks the same line, timeout or retry as the two
before it.
