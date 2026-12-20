# Authoring a skill

A skill is text that an agent reads as instructions. Every line costs attention, so keep only
the lines that change what the agent does.

1. Say when the skill applies and what it makes the agent do differently. Put when to use it in
   the front matter's `description`, because an agent picks skills by it.
2. Read the skills around it. If one covers the job, extend it and do not add another.
3. Write the steps that tell the agent what to do, in the order that it does them. Link to a file
   and do not repeat it.
4. Give a reason only where the rule is confusing without one. Show the failure that the rule
   prevents when the agent would otherwise miss it.
5. Turn each rule that can be a check into one, such as a test, a lint or a script. Keep at most
   one line in the skill that points at the check.
6. Use relative links that stay inside the skills folder. Put nothing in a skill that only one
   environment understands, because the environment adds its own rules.
7. Run the project's checks on the skills.
8. Try the skill on a real task, and read what the agent did. Cut each line that did not change
   what it did.

**Report:** what the skill is for, the decisions that shaped it, and the checks that you ran.
