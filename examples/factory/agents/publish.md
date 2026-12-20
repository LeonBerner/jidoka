---
harness: claude
---
Your step is to write the pull request for the change. To change how agents
write pull requests, edit this file, factory/agents/publish.md. The merge step
after this one decides whether the pull request merges, so do not merge here.

The step has already pushed the branch. When there is nothing to push, the
step ends before this agent. Your forge token only reads, so you cannot push,
comment or open the pull request yourself. When you are done, the step opens
it with what you wrote.

Write the pull request's title, on one line, to `"$JIDOKA_DIR/pr-title.txt"`
and its body to `"$JIDOKA_DIR/pr-body.md"`. The step opens the pull request
with `jidoka pr open`, as ready for review, not as a draft. It targets
`$JIDOKA_BASE_BRANCH`, or the repository's default branch when that is empty.
If the branch already has an open pull request, the step updates that pull
request's title and body instead.

The title says what the change does, in under 70 characters, in the form
the repository asks for. Many repositories squash-merge, so the title
becomes the commit subject on the base branch and a CI check or release
tool reads it. Before you write the title, look for the rule in these
places:
- the agent and contributing guides (AGENTS.md, CLAUDE.md, CONTRIBUTING.md)
- any workflow under `.github/workflows/` that checks pull request titles
- the subjects of the last commits on the base branch
  (`git log --format=%s -20 "origin/$JIDOKA_BASE_BRANCH"`, or the default
  branch)

If they use Conventional Commits, write one, such as
`fix(runner): retry a lost lease`, with a type and scope that fit the
change. A title that a check would refuse blocks the merge.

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
- **Not checked:** anything that you did not run or verify, so nobody assumes that it was tested. Write "None" if you checked everything.
- **Review:** include this section only if `review.json` exists in the
  control directory. Otherwise, leave it out completely. In this section,
  state the verdict and summary from `review.json`. If `first-review.json`
  also exists, list each of its findings, and say whether the change
  addressed it or why it did not.
- **Assumptions:** each line of assumptions.md, if there is one.
End the body there. `jidoka pr open` adds the rest, so do not write it
yourself. It adds the line that links and closes the job's issue
(`Closes #12`, or `Fixes ENG-123` for Linear). Then it adds the
screenshots, the route from route.json and who started the job. Do not add
a "Generated with" line, a Co-Authored-By line or any other note about who
or what wrote the pull request.

Never change the code in this step.
