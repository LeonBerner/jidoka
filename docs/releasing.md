# Releasing

## Commit titles

GitHub squash-merges each pull request, so the PR title becomes the commit subject on `main`. Write it
as a Conventional Commit, `type(scope): subject` with the scope optional. The `PR title` check
accepts `feat`, `fix`, `perf`, `revert`, `docs`, `chore`, `ci`, `test`, `refactor`, `build` and
`style`. Mark a breaking change with `!`, as in `feat!: drop the v1 webhook payload`.

## Release

[Release-please](https://github.com/googleapis/release-please) keeps one release PR open and
updates it on every merge to `main`. It proposes the next version and the changelog, and bumps
the version pins in the docs. Only `feat`, `fix`, `perf` and `revert` appear in the changelog.
Below 1.0, `feat` and breaking changes bump the minor version and everything else bumps the patch.

Merging the release PR is the release. The owner merges it by hand. Nothing merges it
automatically. The `Release` workflow then tags the merge commit, creates a draft GitHub
release, uploads the binaries, pushes the container images, and only then publishes the release.

## Signing key

The `Release` workflow signs each release's `checksums.txt` into `checksums.txt.sig`. It uses
the Ed25519 key in the `RELEASE_SIGNING_KEY` secret. `jidoka update` installs only a release whose
signature verifies against the public half, `internal/updater/release-key.pem`. To replace the
key, make a new one, commit its public half, and store the private half as the secret:

```sh
openssl genpkey -algorithm ed25519 -out release-signing-key.pem
openssl pkey -in release-signing-key.pem -pubout -out internal/updater/release-key.pem
gh secret set RELEASE_SIGNING_KEY < release-signing-key.pem && rm release-signing-key.pem
```

A binary trusts only the key that it was built with. To install a release made with a new key
over a binary built with the old key, use `install.sh`. `jidoka update` cannot do it.

## Pick the version

To pick the version yourself, add a `Release-As: 1.0.0` line to the squash commit message when
you merge a pull request. To add commits whose titles did not follow these rules to the
next changelog, put a `BEGIN_COMMIT_OVERRIDE` block in the release PR's description.

## Try a release build

To check that a release builds without publishing anything, run the `Release` workflow by hand
with a test version such as `v0.2.0-test.1`. It builds and verifies the release set and stops.
