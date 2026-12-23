# internal/archtest

The repository's guardrails, as tests.

## Owns

- The dependency rule: `rules` in `imports_test.go`, from
  [ADR 0001](../../docs/adr/0001-modular-monolith.md).
- The vocabulary rule: `allowedWords` in `vocabulary_test.go`, from [GLOSSARY.md](../../GLOSSARY.md).
- The file-size limit (`maxLines`), module guides and test tiers in `guardrails.go`, with
  `oversized` in `guardrails_test.go` and the list in
  [scripts/test-tiers.txt](../../scripts/test-tiers.txt).
- The docs tests rule in `guardrails.go`. Every package whose tests read a doc is in
  [scripts/docs-tests.txt](../../scripts/docs-tests.txt). CI runs only that list for a pull
  request that changes only docs.
- The PostgreSQL tests rule in `guardrails.go`. The PostgreSQL job in
  [ci.yml](../../.github/workflows/ci.yml) runs every package whose tests open PostgreSQL through
  `databasetest`, except those in `notOnPostgresInCI`.
- The skills rule in `skills.go`: nothing under `skills/` mentions `JIDOKA_` or `factory/`. The
  rest of what a skill needs, `factory.CheckSkills` checks, as every factory does when it loads.
- The formal checks rule in `verify.go`. Every folder under `.jidoka/verify/` is a check, and
  its `SKILL.md` parses with `ship.ParseFormalCheck`, as `jidoka verify` reads it. Every path it
  covers is tracked, and every `#symbol` is a top-level declaration of its Go file. A cover that
  is gone never drifts, so its check would stop guarding the code. It checks only the form of
  `sync_commit`, because CI's shallow clone has no older commit to look up.
- The writing rule in `prose.go` and `comments.go`: the parts of
  [docs/writing.md](../../docs/writing.md) that a program can check. It reads Markdown prose,
  and the comments in Go, proto, TypeScript, shell and Python files (`commentText`). That text
  has no semicolon, dash,
  contraction, `filler` word, `progressive` or `perfect` verb form. No sentence is longer than
  `maxWords`, or `maxStepWords` in a numbered step. No paragraph is longer than `maxSentences`,
  and no numbered step longer than `maxStepSentences`. No doc has the name of an agent's
  instruction file in another case (`instructionFile`).
- The page limit (`maxPageWords`) in `prose.go`, for the pages in `docs/` and at the root.
  `longPages` in `prose_test.go` lists the pages that are over it.

## Invariants

- The dependency rule has no list of exceptions (ADR 0001). Fix a forbidden import by moving the
  code, or by an interface the importing module defines. Do not widen a rule's `mayOnly` to make
  it pass. Add a rule when a new module appears.
- `allowedWords` only shrinks: an entry that excuses nothing fails, unless it is `standing`. Add
  one only for history or a name someone else owns, with its reason, on the narrowest line
  pattern.
- `oversized` only shrinks. Never add a file or raise an entry: split the file by concept. When a
  listed file shrinks, lower its entry to the new count, and drop it at `maxLines` or below.
- Every folder under `internal/` or `cmd/` with Go code, and `api`, has an `AGENTS.md` with
  `## Owns`, `## Invariants` and `## Tests`, in that order.
- Every package with tests is in `scripts/test-tiers.txt` once, as `unit`, `contract` or `e2e`.
  [docs/development.md](../../docs/development.md#tests) says what each tier may do. Put a
  package in the cheapest tier its tests fit.
- Every package whose tests open a doc is in `scripts/docs-tests.txt`, and every package there
  has tests. A test opens a doc through a path into `docs/`, a root Markdown file, or `"docs"`
  joined to the root. A test
  that finds a doc another way is not seen, so list its package by hand.
- `longPages` only shrinks, as `oversized` does. Never add a page or raise an entry: trim the page,
  or split it by topic.
- The rest of the writing rule has no list of exceptions. Fix a hit by rewriting the sentence. Do
  not raise a limit. Put a word that the rule names, such as a filler word that a guide quotes, in a
  code span.
- The checks read the files git tracks, so `git add` a new file before you run them. Each check
  is a function with its own test on a fake file map. Change both together.

## Tests

- `go test ./internal/archtest` (contract). It runs `go list` and `git ls-files` on the whole
  repository.
