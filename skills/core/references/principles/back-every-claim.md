# Back every claim

Put the evidence next to every fact, cause and number you report. What you cannot back, label as
a guess.

| Claim | Evidence |
| --- | --- |
| How the code behaves | A file and line, or a test you ran |
| What happened | The command and its output |
| Why it was built this way | The commit, pull request or design note |
| A number | How you measured it, and what limits it |

- Use `measured` for what you ran, `read` for what you found in code or docs, and `guess` for the
  rest.
- A number needs its explanation before you act on it. Find what limits it, and rule out that it
  measured something other than the work.
- Do not hand a reader a check you could have run yourself.
