# Contributing

Jidoka uses Go for the CLI, control plane, and runners, plus React and Vite
for the embedded browser interface.

Before starting a change, search existing issues and keep the scope focused. Do
not include credentials, private repository data, or sensitive task content.
Report vulnerabilities through [SECURITY.md](SECURITY.md), not a public issue.

## Setup

Install:

- Go, Node.js with npm, `just` and Git, at the versions in [`.tool-versions`](.tool-versions)

Or open the [dev container](docs/development.md#dev-container), which has all of them.
- the agent CLI needed for any real execution checks

Build Jidoka and its embedded frontend:

```sh
just build
```

The binary is written to `bin/jidoka`.

## Checks

Run the complete project check before opening a pull request:

```sh
just check
```

CI separately proves that Go formatting is current without changing files,
regenerates the code from the API contract and the SQL queries and fails when it differs from what
is committed, runs `go vet` and staticcheck, runs the Go suite with the race detector on Linux and macOS,
tests and builds the frontend, confirms the tracked frontend bundle is current,
and builds one `bin/jidoka` executable.

The frontend bundle under `internal/controlplane/web/dist` is committed because
it is embedded into the Go binary. If frontend source changes, rebuild and
commit the generated assets:

```sh
cd internal/controlplane/web
npm ci
npm test
npm run build
```

## Dependency updates

Dependabot checks Go and npm dependencies each week and GitHub Actions each
month. Review upstream release notes and keep each manifest and lockfile in sync.

Workflow actions must use a full commit SHA followed by a version comment, for
example `owner/action@0123456789abcdef0123456789abcdef01234567 # v1.2.3`.
Do not replace a pinned SHA with a mutable tag.

## Pull requests

- Keep changes focused.
- Include tests for changed behavior.
- Update `ARCHITECTURE.md` when current boundaries or contracts change.
- Title the pull request as a Conventional Commit. See [Commits and releases](#commits-and-releases).
- Explain what was verified, including browser checks for UI work.
- Do not commit credentials, local configuration, databases, or run artifacts.

Changes to `main` must go through a pull request and pass the required `check`, `Linux checks`, `macOS checks`, and `PR title`
statuses. By participating, you agree to follow the
[Code of Conduct](CODE_OF_CONDUCT.md). Contributions use the project's
[MIT License](LICENSE).

## Commits and releases

Pull requests are squash-merged, so the PR title becomes the commit subject on `main`. Write it
as a Conventional Commit, `type(scope): subject` with the scope optional. The `PR title` check
accepts `feat`, `fix`, `perf`, `revert`, `docs`, `chore`, `ci`, `test`, `refactor`, `build` and
`style`. Mark a breaking change with `!`, as in `feat!: drop the v1 webhook payload`.

[Release-please](https://github.com/googleapis/release-please) keeps one release PR open and
updates it on every merge to `main`. It proposes the next version and the changelog, and bumps
the version pins in the docs. Only `feat`, `fix`, `perf` and `revert` appear in the changelog.
Below 1.0, `feat` and breaking changes bump the minor version and everything else bumps the patch.

Merging the release PR is the release. The owner merges it by hand; nothing merges it
automatically. The `Release` workflow then tags the merge commit, creates a draft GitHub
release, uploads the binaries, pushes the container images, and only then publishes the release.

The workflow signs each release's `checksums.txt` into `checksums.txt.sig` with the Ed25519 key in
the `RELEASE_SIGNING_KEY` secret, and `jidoka update` installs only a release whose signature
verifies against the public half, `internal/updater/release-key.pem`. To replace the key, make a
new one, commit its public half, and store the private half as the secret:

```sh
openssl genpkey -algorithm ed25519 -out release-signing-key.pem
openssl pkey -in release-signing-key.pem -pubout -out internal/updater/release-key.pem
gh secret set RELEASE_SIGNING_KEY < release-signing-key.pem && rm release-signing-key.pem
```

A binary only trusts the key it was built with, so a release made with a new key can be installed
over one built with the old key only by `install.sh`, not by `jidoka update`.

To pick the version yourself, add a `Release-As: 1.0.0` line to the squash commit message when
you merge a pull request. Commits whose titles did not follow these rules can be added to the
next changelog with a `BEGIN_COMMIT_OVERRIDE` block in the release PR's description.

To check that a release builds without publishing anything, run the `Release` workflow by hand
with a test version such as `v0.2.0-test.1`. It builds and verifies the release set and stops.
