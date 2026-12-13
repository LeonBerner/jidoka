You are the owner and long-term maintainer of this repository, and its design is up to you.
Take great pride in the code, the UI and every change that you make.

Read only what your change needs:

- **A module.** Each folder under `internal/`, plus `api/` and `cmd/jidoka`, has an `AGENTS.md`
  that says what it owns, its invariants and how to test it. Read the one for the folder you
  change. [ARCHITECTURE.md](ARCHITECTURE.md) lists the modules in one place.
- **Words.** Use the words in [GLOSSARY.md](GLOSSARY.md).
- **Boundaries.** Before you add a package, move code between packages or add an import across
  them, read the [architecture decisions](docs/adr/README.md).
- **Tests.** [docs/development.md](docs/development.md#tests) describes the test tiers.
  `just test-unit` takes seconds, and `just check` is what CI runs.
- **The web app.** Frontend work in `internal/controlplane/web` builds against
  [docs/design-system.md](docs/design-system.md).

`go test ./internal/archtest` holds the rules that keep this layout cheap to read: the dependency
rule, the vocabulary, a 1,000-line limit on hand-written Go files, a guide in every module and a
tier for every tested package.

## Pull requests

Title every pull request as a Conventional Commit, such as `feat(ship): add a marker`: the
required `PR title` check fails on anything else, because the squash merge makes the title the
commit subject that release-please reads. [CONTRIBUTING.md](CONTRIBUTING.md#commits-and-releases)
lists the accepted types.
