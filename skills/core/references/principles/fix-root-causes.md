# Fix root causes

Fix the first place the system did something wrong, not the place the symptom showed up.

- Ask "why" until the answer is a wrong decision in the code. Read the real state to answer it.
- Ask whether the state that caused the symptom should exist. If it should, handle it where the
  code broke. If it should not, a guard there hides the bug: find what made the state.
- Guards, retries, caught-and-ignored errors and clamped values are the usual ways to hide a
  bug. Use one only when the state it handles is legitimate.
- Fix the pattern. Search for every place with the same fault and fix them together.
