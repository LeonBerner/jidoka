# Writing

Write Jidoka's docs about 80% of the way to
[ASD-STE100 Simplified Technical English](https://www.asd-ste100.org/), the controlled
English of aircraft maintenance manuals. In October 2026 Andrej Karpathy suggested this level
for text that language models write, because the full standard is strict.

Two kinds of reader read these docs: people, and agents that load a guide into their context.
Short sentences with one meaning each help both. A person reads a sentence once. An agent spends
fewer tokens on it and finds no second meaning.

These rules apply to every Markdown file that a person writes: docs, guides, ADRs, skills, agent
prompts and merge policies. They also apply to commit messages, pull requests, issues and code
comments. Text in the web app follows the [voice rules](design-system.md#voice) too.
`CHANGELOG.md` is exempt, because release-please writes it.

## Sentences

- Give each sentence one idea. Two facts that belong together can share a sentence with
  "and", "but" or "because".
- Aim for 20 words in a sentence. Never write more than 25. Count a code span, a link, a name or
  a number with its unit as one word.
- Write an instruction in the imperative: "Run `just generate`."
- Put a condition before the instruction: "If the run fails, retry it."
- Use the active voice, and name the actor. Write "The control plane claims the run", not
  "The run is claimed".
- Use simple tenses: the present, the past, "will" for the future, and the imperative.
- Keep the small words. Do not drop "the", "a" or "that" to save space. A heading, a table
  cell or a list label can be a fragment.
- Do not use a semicolon. Write two sentences, or a list.
- Do not use an em dash or an en dash. Use a full stop, a comma, a colon or parentheses.
- Do not start a sentence with "So" or "But" to join it to the last one. If two sentences need
  the join, write one sentence with "so" or "but".

## Words

- Use the words in the [glossary](../GLOSSARY.md). Give each word one meaning, and do not
  change a word for variety. A job is always a job.
- Use a verb, not a noun made from it. Write "Check the log", not "Perform a check of the log".
- Use a one-word verb when a common one exists. Write "remove", not "take out".
- Put no more than three nouns in a row. Write "the handler that sets queue priority", not "the
  queue priority handler".
- Use "must" for a rule, "can" for what is possible, and "will" for the future. Use "should"
  only for advice that a reader can choose not to follow. Use "may" only for real doubt.
- Do not write contractions in docs. Text in the web app can use them.
- Say the exact thing. Do not write hype or filler, such as `robust`, `seamless`, `leverage`,
  `utilize`, `crucial`, `pivotal`, `additionally`, `moreover`, `in order to` or `note that`.

## Paragraphs and lists

- Give each paragraph one topic, and put the topic in its first sentence. Write no more than six
  sentences in a paragraph.
- Write a sequence of steps as a numbered list. Give each step one instruction. A step can add
  one or two sentences about the result. If a step needs more, it is two steps, or the extra
  text is a description that belongs before the list.
- Do not use a numbered list for anything that is not steps. Use a bullet list for three or
  more options, conditions or facts of the same kind.
- Put a warning before the step that it protects, not after it.
- Do not use bold for emphasis. Use bold only for these:
  - the term that a sentence defines
  - the label at the start of a list item
  - a label of the web app that the reader looks for, such as **New job**
- Use a table for facts that have the same fields, such as settings with a type and a default.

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

Some files have a fixed shape. Keep it, and write its prose by these rules:

- A module guide (`AGENTS.md`) has `## Owns`, `## Invariants` and `## Tests`.
- An ADR has its context, the decision and its consequences.
- A skill or an agent prompt is a set of instructions to an agent. Write it in the imperative.

## What the 80% leaves out

The full standard has a dictionary of about 900 approved words, and each word has one approved
meaning. Jidoka does not use the dictionary. Use the plain, common word, and the words in the
glossary. The full standard also forbids "may" and "should". Jidoka keeps "should" for advice and
"may" for real doubt.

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

`go test ./internal/archtest` checks the rules that a program can check, in every Markdown file
that a person writes. It fails on each of these in prose:

- a semicolon, a dash, a contraction or a filler word
- a sentence that starts with "So" or "But"
- a sentence of more than 25 words
- a paragraph or a list item of more than six sentences
- a numbered step of more than three sentences

It does not read code blocks, code spans, link targets, HTML or front matter. A table cell and a
heading can be fragments, so it does not count their words. It skips text in quotes for
contractions, because that text is what a program prints or a person types.

The check cannot see the voice, the tense, the meaning of a word or the shape of a page. A
reviewer checks those rules against this page.
