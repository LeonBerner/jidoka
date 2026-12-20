# Writing

Write Jidoka's docs about 80% of the way to
[ASD-STE100 Simplified Technical English](https://www.asd-ste100.org/), the controlled
English of aircraft maintenance manuals. In October 2026 Andrej Karpathy suggested this level
for text that language models write, because the full standard is strict.

Two kinds of reader read these docs: people, and the agents that load a guide into their
context. Short sentences with one meaning each help both. A person reads them once. An agent
spends fewer tokens on them and finds no second meaning.

These rules apply to every Markdown file a person writes: docs, guides, ADRs, skills, agent
prompts and merge policies. They also apply to commit messages, pull requests, issues and code
comments. Text in the web app also follows the [voice rules](design-system.md#voice).
`CHANGELOG.md` is exempt, because release-please writes it.

## Sentences

1. Give each sentence one idea. Two facts that belong together can share a sentence with
   "and", "but" or "because".
2. Keep a procedure sentence to 20 words and a description sentence to 25. A sentence can run a
   few words over. Count a code span, a link, a name or a number with its unit as one word.
3. Write an instruction in the imperative: "Run `just generate`."
4. Put a condition before the instruction: "If the run fails, retry it."
5. Use the active voice, and name the actor. Write "The control plane claims the run", not
   "The run is claimed".
6. Use simple tenses: the present, the past, "will" for the future, and the imperative.
7. Keep the small words. Do not drop "the", "a" or "that" to save space. A heading, a table
   cell or a list label can be a fragment.
8. Do not use a semicolon. Write two sentences, or a list.
9. Do not use an em dash or an en dash. Use a full stop, a comma, a colon or parentheses.

## Words

1. Use the words in the [glossary](../GLOSSARY.md). Give each word one meaning, and do not
   change a word for variety. A job is always a job.
2. Use a verb, not a noun made from it. Write "Check the log", not "Perform a check of the log".
3. Use a one-word verb when a common one exists. Write "remove", not "take out".
4. Put no more than three nouns in a row. Write "the handler that sets queue priority", not "the
   queue priority handler".
5. Use "must" for a rule, "can" for what is possible, and "will" for the future. Use "should"
   only for advice that a reader can choose not to follow, and "may" only for real doubt. A rule
   says "must", or gives the instruction.
6. Do not write contractions in docs. Text in the web app can use them.
7. Say the exact thing. Do not write hype or filler, such as `robust`, `seamless`, `leverage`,
   `utilize`, `crucial`, `pivotal`, `additionally`, `moreover`, `in order to` or `note that`.

## Structure

1. Start with what the reader needs: what a thing does, or what to do. Do not write about the
   document, such as "This section describes".
2. Give each paragraph one topic. Put the topic in its first sentence.
3. Write a sequence of steps as a numbered list, with one instruction in each step.
4. Write three or more options or conditions as a list.
5. Put a warning before the step it protects, not after it.
6. Keep procedures and descriptions apart. Explain how a thing works, then say what to do.
7. Use bold only for a term that a sentence defines. Do not use bold for emphasis.

## What the 80% leaves out

The full standard has a dictionary of about 900 approved words, and each word has one approved
meaning. Jidoka does not use the dictionary. Use the plain, common word, and the words in the
glossary. The full standard also forbids "may" and "should", and it puts a hard limit on
sentence length. Jidoka keeps "may" and "should" for real doubt, and lets a sentence run a few
words over.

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
that a person writes. It fails on a semicolon, a dash or a filler word in prose, and on a
sentence of more than 30 words. It does not read code blocks, code spans, link targets, HTML or
front matter. A table cell and a heading can be fragments, so it does not count their words.

The check cannot see the voice, the tense, the meaning of a word or the structure of a page.
A reviewer checks those rules against this page.
