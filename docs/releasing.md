# Releasing

[Release-please](https://github.com/googleapis/release-please) and the `Release` workflow make each
Tsune release from the commit titles on `main`. The owner releases a version by merging one pull
request. Read this page to title a pull request, to cut a release or to replace the key that signs
releases.

> **Note:** Releases are paused. The first release of Tsune starts the versions again at `0.1.0`.
> Until then the `Release` workflow runs only by hand, as a test build, and release-please opens no
> release PR.

## Title a pull request

1. Write the title as a Conventional Commit: `type(scope): subject`. The scope is optional.
2. Pick a type from the [commit titles](#commit-titles) table.
3. If the change breaks something, add `!` after the type or scope, as in
   `feat!: drop the v1 webhook payload`.

The `PR title` check fails on a title that does not follow these rules.

## Release a version

1. Open the release PR that release-please keeps open.
2. Read the version and the changelog that it proposes.
3. Merge the release PR by hand. The merge is the release.

Nothing merges the release PR automatically.

## Start releases again

1. Delete the releases and the tags from before the new name: `v0.1.0`, `v0.2.0` and `v0.4.0` to
   `v0.9.0`. Release-please must create the tag `v0.1.0`, and it fails on a tag that exists.
2. Close the old release PR, if one is open.
3. Give the `Release` workflow its `push` trigger for `main` back.
4. Merge the release PR that release-please then opens. It proposes `0.1.0`.
5. After the release, remove the notes that say that no release of Tsune exists. They are in
   `README.md`, `docs/quick-start.md`, `docs/docker.md`, `docs/runners.md` and
   `docs/vm-deployment.md`.

The repository already has the settings for the first release:

| File | Setting | Why |
| --- | --- | --- |
| `.release-please-manifest.json` | `0.0.0` | It says that no release exists, so release-please finds no earlier release |
| `release-please-config.json` | `"initial-version": "0.1.0"` | Without it, release-please proposes `1.0.0` as the first version |
| `release-please-config.json` | `bootstrap-sha` | It names the last commit before the rename. Without it, the first changelog lists the whole history |

After the first release, release-please reads neither `initial-version` nor `bootstrap-sha`.

## Pick the version

1. Merge a pull request with a `Release-As: 1.0.0` line in the squash commit message. Release-please
   then proposes that version.

## Add old commits to the changelog

1. Put a `BEGIN_COMMIT_OVERRIDE` block in the release PR's description. List in it the commits whose
   titles did not follow the rules.

## Try a release build

1. Run the `Release` workflow by hand with a test version, such as `v0.2.0-test.1`. The workflow
   builds and verifies the release set, and then stops. It publishes nothing.

## Replace the signing key

1. Run these commands. They make a new Ed25519 key and write its public half into the repository.
   Then they store the private half as the `RELEASE_SIGNING_KEY` secret and delete its file.

   ```sh
   openssl genpkey -algorithm ed25519 -out release-signing-key.pem
   openssl pkey -in release-signing-key.pem -pubout -out internal/updater/release-key.pem
   gh secret set RELEASE_SIGNING_KEY < release-signing-key.pem && rm release-signing-key.pem
   ```

2. Commit `internal/updater/release-key.pem`.
3. Install the first release signed with the new key with `install.sh`. `tsune update` cannot
   install it over a binary built with the old key.

## Commit titles

The `PR title` check accepts these types:

| Type | In the changelog | Version bump below 1.0 |
| --- | --- | --- |
| `feat` | Yes | Minor |
| `fix` | Yes | Patch |
| `perf` | Yes | Patch |
| `revert` | Yes | Patch |
| `docs` | No | Patch |
| `chore` | No | Patch |
| `ci` | No | Patch |
| `test` | No | Patch |
| `refactor` | No | Patch |
| `build` | No | Patch |
| `style` | No | Patch |

A breaking change, marked with `!`, bumps the minor version below 1.0.

## How it works

GitHub squash-merges each pull request, so the PR title becomes the commit subject on `main`.
Release-please reads those subjects. It keeps one release PR open and updates it on every merge to
`main`. The release PR proposes the next version and the changelog, and bumps the version pins in
the docs.

When the owner merges the release PR, the `Release` workflow tags the merge commit and creates a
draft GitHub release. It runs every CI check on the tag, then uploads the binaries and pushes the
container images. Only then does it publish the release. If a check fails by chance, run the failed
jobs again. If the code is wrong, delete the draft and its tag, and release the fix.

### The web app

`scripts/release.sh` builds the web app and embeds it with the build tag `webapp`. The build fails when
the web app is missing. `scripts/verify-release.sh` checks the tag in each archive. It also starts the
binary for its own platform, and checks that the binary serves the web app.

### Signatures

The `Release` workflow signs each release's `checksums.txt` into `checksums.txt.sig`. It uses the
Ed25519 key in the `RELEASE_SIGNING_KEY` secret. `tsune update` installs only a release whose
signature verifies against the public half, `internal/updater/release-key.pem`.

A binary trusts only the key that it was built with. For that reason, only `install.sh` can install
a release made with a new key over a binary built with the old key.
