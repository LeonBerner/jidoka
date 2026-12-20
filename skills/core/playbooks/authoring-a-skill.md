# Authoring a skill

A skill is text an agent reads as instructions. Every line costs attention, so keep only the
lines that change what the agent does.

1. **Name the job.** Say when the skill applies and what it makes the agent do differently. The
   front matter's `description` says when to use it, because an agent picks skills by it.
2. **Find what exists.** Read the skills around it. Extend one that covers the job before you
   add another, and link to a file rather than repeat it.
3. **Write the steps.** Tell the agent what to do, in the order it does it. Give a reason only
   where the rule is confusing without one. Show the failure the rule prevents when the agent
   would otherwise miss it.
4. **Prefer structure to text.** A rule can be a check, such as a test, a lint or a script. In
   that case, write the check and keep at most one line that points at it.
5. **Keep links working.** Use relative links that stay inside the skills folder. Put nothing
   in a skill that only one environment understands. The environment adds its own rules.
6. **Run the project's checks on the skills.** Then try the skill on a real task and read what
   the agent did. Cut each line that did not change what it did.

**Report:** what the skill is for, the decisions that shaped it, and the checks you ran.
