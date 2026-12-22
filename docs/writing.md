# Writing

Write everything in Jidoka about 80% of the way to
[ASD-STE100 Simplified Technical English](https://www.asd-ste100.org/), the controlled
English of aircraft maintenance manuals. In October 2026 Andrej Karpathy suggested this level
for text that language models write, because the full standard is strict.

Two kinds of reader read Jidoka's text: people, and agents that load it into their context.
Short sentences with one meaning each help both. A person reads a sentence once. An agent spends
fewer tokens on it and finds no second meaning.

## What the rules cover

The rules apply to all text that a person or an agent writes in Jidoka:

- Markdown files: docs, guides, ADRs, skills, agent prompts and merge policies
- comments in Go, proto, TypeScript, shell and Python files
- the help text of the CLI
- the text that Jidoka posts, such as its comments on issues and pull requests
- commit messages, pull requests and issues

Text in the web app also follows the [voice rules](design-system.md#voice). `CHANGELOG.md` is
exempt, because release-please writes it from the commit titles.

## Sentences

- Give each sentence one idea. Two facts that belong together can share a sentence.
- In a procedure, write no more than 20 words in a sentence. In a description, write no more than
  25. Count a code span, a link, a name or a number with its unit as one word.
- Write an instruction in the imperative: "Run `just generate`." Give one instruction in each
  sentence.
- Put a condition before the instruction: "If the run fails, retry it."
- Keep the small words. Do not drop "the", "a" or "that" to save space. A heading, a table
  cell or a list label can be a fragment.
- Link related sentences with a connecting word, such as "then", "because", "if", "so" or "as a
  result".
- Do not use a semicolon. Write two sentences, or a list.

## Verbs

- Use only these forms of a verb:
  - the imperative and the infinitive
  - the simple present and the simple past
  - the future with "will"
  - the past participle as an adjective, such as "the merged pull request"
- Do not use the "-ing" form as a verb. Write "The job runs", not "The job is running". An
  "-ing" word can be a name, such as "logging" or the job state `running`.
- Do not use the perfect tenses. Write "The run failed", not "The run has failed".
- Use the active voice, and name the actor. Write "The control plane claims the run", not
  "The run is claimed". In a description, use the passive only when the actor is unknown or does
  not matter. In a procedure, never use the passive.
- Use a verb, not a noun made from it. Write "Check the log", not "Perform a check of the log".
- Use a one-word verb when a common one exists. Write "remove", not "take out".
- Use "must" for a rule, "can" for what is possible, and "will" for the future. Use "should"
  only for advice that a reader can choose not to follow. Use "may" only for real doubt.

## Words

- Use the words in the [glossary](../GLOSSARY.md). Give each word one meaning, and do not
  change a word for variety. A job is always a job.
- Put no more than three nouns in a row. Write "the handler that sets queue priority", not "the
  queue priority handler".
- Write the words of an abbreviation out. Write "such as", not `e.g.`, and "that is", not
  `i.e.`. Do not end a list with `etc.`: give the full list, or say what the list includes.
- Say the exact thing. Do not write hype or filler.

## Paragraphs and lists

- Give each paragraph one topic, and put the topic in its first sentence. Write no more than six
  sentences in a paragraph.
- Write a sequence of steps as a numbered list. Give each step one instruction. A step can add
  one or two sentences about the result. If a step needs more, it is two steps, or the extra
  text is a description that belongs before the list.
- Do not use a numbered list for anything that is not steps. Use a bullet list for three or
  more options, conditions or facts of the same kind.
- Use a table for facts that have the same fields, such as settings with a type and a default.
- Do not use bold for emphasis. Use bold only for these:
  - the term that a sentence defines
  - the label at the start of a list item
  - a label of the web app that the reader looks for, such as **New job**

## Notes, cautions and warnings

- A note gives information. It never gives an instruction.
- A caution tells the reader how to prevent a loss of data, money or access. A warning tells the
  reader how to prevent harm to people, or a leak of a secret.
- Put a caution or a warning before the step that it protects. Start it with the instruction or
  the condition, then give the risk:

  ```text
  **Caution:** Back up the database before you upgrade. A failed upgrade can leave the schema
  half migrated.
  ```

## The shape of a page

Start each page with what the reader needs. The first paragraph says what the thing is and why a
reader uses it. Do not write about the page itself, such as `This section describes`.

Then keep procedures and descriptions apart. A topic page has these parts, in this order, and
leaves out a part that it does not need:

- **What it is**: the first paragraph, with no heading.
- **Set it up**, or a heading that names the task, such as "Add a runner": numbered steps.
- **Reference**: tables of settings, fields, commands or values.
- **How it works**: the description of what Jidoka does, and why.
- **Limits**: what it does not do, and what to do when it fails.

Name a procedure's heading with the task, in the imperative: "Install the app". Name any other
heading with a noun: "Gate settings".

A page has at most 2,500 words of prose. Tables, code blocks and headings do not count. If a page is
over the limit, ask who needs each paragraph:

| Who needs it | What to do |
| --- | --- |
| A person who does the task | Keep it with the task |
| A person who looks up a value | Put it in a table under the reference |
| A person who must predict what Jidoka does | Keep it in "How it works", in fewer words |
| Only a person who changes the code | Move it to the module's `AGENTS.md`. If that file, an ADR or a test already says it, delete it |
| A reader of another guide | Keep it in one guide, and link to it |

If the page is still too long, split it by topic, and list the new page in
[the index of the docs](README.md). Keep every caution, every limit and every statement about what
Jidoka does not protect. If you move a heading, change every link to it.

Some files have a fixed shape. Keep it, and write its prose by these rules:

- A module guide (`AGENTS.md`) has `## Owns`, `## Invariants` and `## Tests`.
- An ADR has its context, the decision and its consequences.
- A skill or an agent prompt is a set of instructions to an agent. Write it in the imperative.

Do not name a doc `agents.md` or `claude.md` in any case. Agents load a file with that name as
instructions, and some file systems ignore case.

## Code, help text and commits

- Do not write a comment by default. Make the code clear with good names, small functions and
  tests whose names are sentences.
- Write a comment only when a competent reader would make a mistake without it. Such a reader
  could break a contract, remove a workaround or a security measure, or misread a value.
- Keep the comment to the sentence that prevents the mistake. Give a link to an ADR or an issue
  where one exists.
- Do not write a doc comment on a test, a test helper or an unexported name. Write one on an
  exported name only in `api/`, where clients read it, or where the rule above asks for it.
- A doc comment starts with the name of the thing that it describes, as Go expects: "Advance
  queues the next run".
- A comment follows the sentence rules. A code example in a comment does not.
- Help text of the CLI says what a command does, in the imperative: "Start a job".
- A commit title is a Conventional Commit, such as `feat(ship): add a marker`. The body says what
  changed and why, in sentences.

## The 80%

The full standard has a dictionary of about 900 approved words, and each word has one approved
meaning. Jidoka does not use the dictionary. Use the plain, common word, and the words in the
glossary. The full standard also bans "may", "should" and phrasal verbs. Jidoka keeps "should"
for advice and "may" for real doubt. It prefers a one-word verb, but it does not ban the others.

Jidoka adds three rules of its own to the standard:

- Do not use an em dash or an en dash. Use a full stop, a comma, a colon or parentheses.
- Do not write contractions. Text in the web app can use them.
- Do not use these filler words: `robust`, `seamless`, `leverage`, `utilize`, `crucial`,
  `pivotal`, `additionally`, `moreover`, `furthermore`, `however`, `in order to` and `note that`.

## Example

Before: one sentence of 65 words, with an em dash.

```text
Extends the single-agent `default` pipeline with `extends: default`, inserts `review` (running
the shipped `review.sh` on a second model family: `harness: codex`, `model: gpt-5-codex`) and
`revise` (`revise.sh`) after `implement`, and overrides `merge` to `jidoka merge --require-gate`
so `review.json` is enforced — without duplicating any scripts or agent prompts.
```

After: four sentences, each with one idea.

```text
The recipe extends the `default` pipeline with `extends: default`. It adds `review` and `revise`
after `implement`. `review` runs the shipped `review.sh` on a second model family:
`harness: codex` and `model: gpt-5-codex`. The recipe copies no script or agent prompt.
```

## The check

`go test ./internal/archtest` checks the rules that a program can check. It reads two kinds of
text that people write:

- the prose of every Markdown file
- the comments in Go, proto, TypeScript, shell and Python files

It fails on each of these:

- a semicolon, a dash, a contraction, a filler word or a Latin abbreviation
- a progressive verb form, such as "is running", or a perfect one, such as "has failed"
- a sentence of more than 25 words, or of more than 20 words in a numbered step
- a paragraph or a list item of more than six sentences
- a numbered step of more than three sentences
- a page in `docs/` or at the root with more than 2,500 words of prose

The page limit does not apply to `CHANGELOG.md` or to a page in a folder under `docs/`, such as an
ADR. The pages that were over the limit when it came in are in `longPages` in
`internal/archtest/prose_test.go`, each with its count. Such a page can only get shorter. The check
asks you to lower its count, and to remove it from the list once it is under the limit.

It does not read code blocks, code spans, link targets, HTML or front matter. In a comment, it
does not read a tool directive or an indented line, because `go doc` shows an indented line as
code. A comment after code on the same line counts as a paragraph of its own. A table cell and a
heading can be fragments, so the check does not count their words. It skips text in quotes for
verb forms and contractions, because that text is what a program prints or a person types.

The check cannot see the other verb rules, the voice, the meaning of a word or the shape of a
page. It does not read the help text of the CLI or the text that Jidoka posts. A reviewer checks
those rules against this page.
