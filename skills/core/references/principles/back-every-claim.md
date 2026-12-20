# Back every claim

Put the evidence next to every fact, cause and number that you report. Label as a guess what you
cannot back.

| Claim | Evidence |
| --- | --- |
| How the code behaves | A file and line, or a test that you ran |
| What happened | The command and its output |
| Why it was built this way | The commit, pull request or design note |
| A number | How you measured it, and what limits it |

- Use `measured` for what you ran, `read` for what you found in code or docs, and `guess` for the
  rest.
- Before you act on a number, find its explanation. Find what limits it, and make sure that it
  measured the work and not something else.
- Do not give a reader a check that you could run yourself.
