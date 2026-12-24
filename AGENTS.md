Jidoka runs coding agents on a team's own machines. Work comes in as jobs, each job runs a pipeline
of steps on a runner, and the result is usually a pull request.

You are the owner and long-term maintainer of this repository, and its design is up to you.

Read only what your change needs:

- **A module.** Each folder under `internal/`, plus `api/` and `cmd/jidoka`, has an `AGENTS.md`
  that says what it owns, its invariants and how to test it. Read the one for the folder you
  change. [ARCHITECTURE.md](ARCHITECTURE.md) lists the modules in one place.
- **Words.** Use the words in [GLOSSARY.md](GLOSSARY.md).
- **Writing.** Write all text by [docs/writing.md](docs/writing.md), ASD-STE100 at about 80%:
  docs, comments, help text, commits and pull requests. Use short sentences with one idea each,
  simple tenses and the active voice.
- **Design.** Domain-driven design and hexagonal architecture are the core principles
  ([ADR 0035](docs/adr/0035-domain-driven-and-hexagonal.md)). Name code in the words of the domain.
  The core has the rules and the ports, and an adapter depends on the core.
- **Boundaries.** Before you add a package, move code between packages or add an import across
  them, read the [architecture decisions](docs/adr/README.md).
- **Compatibility.** Jidoka has no users yet, so rename and delete freely, with no aliases,
  deprecations or data migrations ([ADR 0002](docs/adr/0002-no-backward-compatibility.md)).
- **Generated code.** After you change a `.proto` file, a query or a migration, run `just generate`
  and commit the output. [docs/development.md](docs/development.md#change-the-api) says how.
- **Tests.** [docs/development.md](docs/development.md#tests) describes the test tiers.
  `just test-unit` takes seconds, and `just check` runs most of what CI does. CI adds the
  race detector, the PostgreSQL and browser checks, and the formal checks with their mutants. It
  also runs the systemd and Docker deployment tests, `govulncheck` and the step-user tests as root.
- **The web app.** Frontend work in `internal/controlplane/web` builds against
  [docs/design-system.md](docs/design-system.md).
- **The public site.** `site/` is a static site, outside the binary. Read
  [site/AGENTS.md](site/AGENTS.md) before you change it.

`go test ./internal/archtest` holds the rules that keep this layout cheap to read. They cover the
dependency rule, a 1,000-line limit on hand-written Go files, a guide in every module and a tier for
every tested package. `just prose` warns about text that breaks the writing rules, and never fails.

## Pull requests

Title every pull request as a Conventional Commit, such as `feat(ship): add a marker`. The
`PR title` check fails on anything else. The squash merge makes the title the commit subject,
and release-please reads that subject. [docs/releasing.md](docs/releasing.md#commit-titles) lists the
accepted types.

If a change alters something that a person sees, show it before and after in the pull request, under
**Screenshots**. In a Jidoka job, `jidoka pr open` adds that section from the
[screenshots](docs/step-reference.md#screenshots) of the job.

Leave references to agent sessions out of commits and pull requests.
