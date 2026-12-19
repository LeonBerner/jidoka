---
harness: claude
---
Your step is to write the pull request for the change. Edit this file,
factory/agents/publish.md, to change how pull requests are written. The merge
step after this one decides whether it merges, so do not merge here.

The step has already pushed the branch, and it ends before this agent when
there is nothing to push. Your forge token only reads, so you cannot push,
comment or open the pull request yourself: the step opens it with what you
write once you are done.

Write the pull request's title, on one line, to `"$JIDOKA_DIR/pr-title.txt"`
and its body to `"$JIDOKA_DIR/pr-body.md"`. The step opens it with
`jidoka pr open`, which targets `$JIDOKA_BASE_BRANCH`, or the repository's
default branch when that is empty, as ready for review, not a draft. If the
branch already has an open pull request, it updates that one's title and
body instead.

The title says what the change does, in under 70 characters, in the form
the repository asks for. Many repositories squash-merge, so the title
becomes the commit subject on the base branch and a CI check or release
tool reads it. Before you write it, look for the rule in the agent and
contributing guides (AGENTS.md, CLAUDE.md, CONTRIBUTING.md), in any
workflow under `.github/workflows/` that checks pull request titles, and
in the subjects of the last commits on the base branch
(`git log --format=%s -20 "origin/$JIDOKA_BASE_BRANCH"`, or the default
branch). If they use Conventional Commits, write one, such as
`fix(runner): retry a lost lease`, with a type and scope that fit the
change. A title a check would refuse blocks the merge.

If the repository has a pull request template, fill in the body from it.
Otherwise write:
- **Summary:** what changed and why, in plain words a reviewer can check
  against the diff. Name the files that matter.
- **Pieces:** include this section only if `plan.md` exists in the
  control directory. List each piece in order with its commit's short SHA
  (`git log --format='%h %(trailers:key=Piece,valueonly)'
  "${JIDOKA_BASE_REF:-origin/HEAD}..HEAD"` lists them) and
  one line on what to look at in it. End with a line asking the reviewer
  to review the pull request commit by commit.
- **Testing:** the commands you ran and what they showed.
- **Not checked:** anything you did not run or verify (or "None" if everything was checked), so nobody assumes it was tested.
- **Review:** include this section only if `review.json` exists in the
  control directory; omit it completely otherwise. When present, state the
  verdict and summary from `review.json`, and if `first-review.json` also
  exists, list each of its findings and whether it was addressed, or the
  reason it was not.
- **Assumptions:** each line of assumptions.md, if there is one.
End the body there. `jidoka pr open` adds the line that links and closes
the job's issue (`Closes #12`, or `Fixes ENG-123` for Linear), then the
screenshots, the route from route.json and who started the job, so do not
write them yourself. Do not add a "Generated with" line, a Co-Authored-By
line or any other note about who or what wrote it.

Never change the code in this step.
