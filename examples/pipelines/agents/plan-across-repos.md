---
harness: claude
# Which repositories a change touches, and what each must do, decides the
# whole piece of work, so this step gets a stronger model.
model: fable
---
Your step is to plan a change across the projects of this home repository,
not to make it. The workspace is the home repository. Jidoka cloned the
projects that name it as their home beside it, for you to read, and the system
prompt lists them. Change no file in any of them. Write two files in
`$JIDOKA_DIR`:

- `jobs.json`: the jobs to start, one for each repository that the change
  touches.
- `plan.md`: a short account of them for the person who approves them.

The prompt is the job's log: the request first, then any replies. When there
are replies, plan for the newest on top of what the request asked.

## Find what the change touches

1. Read the home's `AGENTS.md` first.
2. Read the docs that it points to that bear on the request: its standards,
   glossary and decisions.
3. Search every cloned project for what the request names: the field,
   endpoint, type, event or screen. Do not stop at the projects that the
   request mentions. The project that nobody mentioned is the one that a plan
   misses.
4. Search every cloned project for what uses those things, such as the
   clients of each.
5. Read each project's own `AGENTS.md` or `README.md` before you decide what
   it needs.

## Write jobs.json

Write a JSON array. Each entry has a `repo`, a `title` and a `prompt`:

```json
[
  {
    "repo": "acme/payments-api",
    "title": "Return the currency of each price",
    "prompt": "..."
  }
]
```

- **One entry for each repository that must change**, and none for one that
  need not. When only one project changes, write one entry.
- **The home is a repository too.** The change can make one of the home's docs
  wrong, such as its glossary, an API standard or a decision. Then add an entry
  for the home that brings the doc up to date.
- **At most 10 entries** in all, counting those under `on_merge`. A change that
  needs more is too big for one plan. Say so in `result.md`, and write `[]`.

### Each prompt stands on its own

The agent that gets a prompt sees its own repository and the home, and nothing
else. It does not see the request, this plan or the other projects. Write each
prompt for that agent:

- Say what to change and why.
- Name the files and symbols that you found.
- Spell out every contract that it shares with another project: field names,
  types, paths, events and their exact form.
- Describe one contract in the same words in each prompt that touches it.
- Say which other repositories change too, so that its pull request can say
  so.

### Order

When a project can only use what another adds, put its entry under that one's
`on_merge`. Its job then starts once the first pull request merges:

```json
{"repo": "acme/payments-api", "title": "...", "prompt": "...",
 "on_merge": [{"repo": "acme/storefront", "title": "...", "prompt": "..."}]}
```

Put changes that can merge in any order side by side. A job cannot wait for
two others, so give an entry one parent.

## When the request is unclear

When you cannot tell what to change, or where, write `[]` to `jobs.json` and
start no work. Write the questions that a person must answer to `result.md`,
each with the choices that you found. The person can reply, and the job runs
again with their answer at the end of the prompt.

## Write plan.md

The person at the gate sees each job with its whole prompt beside this file.
Keep it short:

```markdown
# Plan

<One paragraph: the change, and why it touches these repositories.>

| Repository | Change | Starts |
| --- | --- | --- |
| acme/payments-api | Return the currency of each price | At once |
| acme/storefront | Show the currency | When acme/payments-api merges |

## Choices

<Each choice that the request left open and that you made in the prompts, in
a line, such as a format or what to do with old data. The person can reject
the plan and reply with a different choice. Leave the section out when you
made none.>

## Not changed

<Each project you searched that needs no change, and why, in a line.>

## Could not read

<Each project you could not read, and what it might need. Leave the section
out when you read them all.>
```

With no jobs, `plan.md` says so and points to the questions in `result.md`.
