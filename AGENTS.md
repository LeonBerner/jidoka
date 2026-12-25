Jidoka runs coding agents on a team's own machines. Work comes in as jobs, each job runs a pipeline
of steps on a runner, and the result is usually a pull request.

You are the owner and long-term maintainer of this repository, and its design is up to you.

## Read before you change

| You change | Read |
| --- | --- |
| Anything, for the first time | [Architecture](ARCHITECTURE.md) |
| A job field, a setting, a harness or a merge rule | [Change paths](docs/dev/change-paths.md) |
| `internal/jobs`, `runs`, `engine`, `orchestrator`, `sources`, `fleet` or a tracker | [Jobs and runs](docs/dev/jobs-and-runs.md) |
| `internal/runner`, `agentrunner`, `dockerrunner`, `kuberunner`, `sandbox`, `egress`, `harness`, `ship`, `forgeauth`, `githubapp`, `identity`, `controlplane` or `cli` | [Security in the code](docs/dev/security.md) |
| `internal/controlplane/web` | [Web app](docs/dev/web.md) and [the design system](docs/design-system.md) |
| `api`, a query, a migration, a test or CI | [Set up and contribute](docs/dev/setup.md) |
| `api/runner` | [The runner protocol](docs/runner-protocol.md) |
| `site` | [site/AGENTS.md](site/AGENTS.md) |

## Commands

| Command | Use |
| --- | --- |
| `just test-unit` | Run the unit tests, in seconds |
| `go test ./internal/<module>/...` | Test one module |
| `go test ./internal/archtest` | Check the imports, the size of files and the test tiers |
| `just generate` | Write the generated code again after a change of a `.proto` file, a query or a migration |
| `just prose` | Warn about text that breaks the writing rules. It never fails. |
| `just check` | Run most of what CI runs, before a pull request |

## Rules

- **Design.** Domain-driven design and hexagonal architecture are the core principles
  ([ADR 0035](docs/adr/0035-domain-driven-and-hexagonal.md)). Name code in the words of the domain.
  The core has the rules and the ports, and an adapter depends on the core.
- **Boundaries.** Before you add a package, move code between packages or add an import across them,
  read the [architecture decisions](docs/adr/README.md).
- **State.** Only `jobs.Decide` changes the state of a job, and only `runs.Decide` that of a run.
- **Access.** The forge decides who can read and write. Check it before you read any state.
- **Compatibility.** Jidoka has no users yet, so rename and delete freely, with no aliases,
  deprecations or data migrations ([ADR 0002](docs/adr/0002-no-backward-compatibility.md)).
- **Generated code.** Never edit it by hand. Commit it with the change that causes it.
- **Size.** A hand-written Go file has at most 1,000 lines.
- **Words.** Use the words in [GLOSSARY.md](GLOSSARY.md).
- **Writing.** Write all text by [docs/writing.md](docs/writing.md), ASD-STE100 at about 80%: docs,
  comments, help text, commits and pull requests. Use short sentences with one idea each, simple
  tenses and the active voice.
- **Comments.** Write none by default. If a reader would make a mistake without one, write one sentence
  beside the code. A rule across modules goes in `docs/dev/`.

## Pull requests

Title every pull request as a Conventional Commit, such as `feat(ship): add a marker`. The
`PR title` check fails on anything else. The squash merge makes the title the commit subject, and
release-please reads that subject. [docs/releasing.md](docs/releasing.md#commit-titles) lists the
accepted types.

If a change alters something that a person sees, show it before and after in the pull request, under
**Screenshots**. In a Jidoka job, `jidoka pr open` adds that section from the
[screenshots](docs/step-reference.md#screenshots) of the job.

Leave references to agent sessions out of commits and pull requests.
