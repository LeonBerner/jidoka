# 0039: The product is Tsune

*   **Status:** Accepted
*   **Date:** 2026-12-26
*   **Epic:** [#913](https://github.com/LeonBerner/tsune/issues/913)

## Context

The product had the name Jidoka. The owner chose the name Tsune for it, with the command `tsune`
and the public site at `tsune.dev`. The repository on GitHub already has the new name.

The old name was in about 1,400 files. It was in the Go module, the program, the API package and
the variables. It was also in the folder in each repository, the branches of jobs, the services and
the images. Jidoka had no users, so [ADR 0002](0002-no-backward-compatibility.md) lets a change
rename without aliases.

## Decision

- **One name.** The product is Tsune, and one change renames it everywhere. The code, the API, the
  variables, the folders, the services, the images and the guides use only the new name.
- **No old name works.** Tsune reads no variable that starts with `JIDOKA_`, no `.jidoka/` folder
  and no `jidoka/` branch. It has no alias and no fallback.
- **Old records keep the old name.** Records 0001 to 0038 say Jidoka, and nobody edits them for the
  name. Where an old record says Jidoka, read Tsune. A record from 0039 on says Tsune.
- **The versions start again.** The first release of Tsune is `0.1.0`. The history of Jidoka, to
  `v0.9.0`, stays in git.

## Consequences

- The Go module is `github.com/LeonBerner/tsune`, the program is `cmd/tsune`, and the API package
  is `tsune.v1`.
- An installation of Jidoka does not continue by itself.
  [Move an installation from Jidoka](../move-from-jidoka.md) has the steps.
- A job on a `jidoka/` branch does not continue, so a person finishes or cancels each job before
  the move.
- A link to `github.com/LeonBerner/jidoka` in an old record still works, because GitHub redirects
  it. A new repository with the old name would end the redirect.
- The index of the records uses the new name in each row. The file name of record 0024 keeps the
  old name.
- The old name also stays in the guide that moves an installation, in this record and in one
  sentence of `CHANGELOG.md`. A link to that guide or to record 0024 has the old name in its target.
- Until the first release of Tsune, the install script and `tsune update` cannot install a release.
