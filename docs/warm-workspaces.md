# Warm workspaces

A **warm workspace** is the workspace and home that a project's setup left at its default branch. A
runner that keeps warm workspaces runs the setup once, and starts each later run of the project
from a copy of what it left. The clone and the installed dependencies are then in place.
`jidoka checkout` fetches instead of cloning, and the agent's first install finds everything there.

A repository names its setup, such as installing its dependencies, in `.jidoka/setup.yaml`. Warm
workspaces are off by default, because a warm workspace takes as much disk as the project's clone
and dependencies.

## Turn on warm workspaces

1. Turn them on in the runner's `runner.yaml`:

   ```yaml
   warm_workspaces: true
   ```

2. On a Kubernetes runner, also
   [name a repository for the images](#keep-warm-workspaces-on-kubernetes).
3. Add `.jidoka/setup.yaml` to the project's default branch:

   ```yaml
   # .jidoka/setup.yaml
   run: |
     npm ci
     go mod download
   key: [package-lock.json, go.sum]
   ```

4. Add what the setup makes, such as `node_modules/`, to `.gitignore`. After the setup, `git status`
   must show nothing.
5. Restart the runner. On a local or Docker runner, `jidoka runner check` prints how much disk the
   warm workspaces take.

The first step's output of each run then starts with a line that says how the run started. The
[first lines](#first-lines-of-a-run) are listed below.

## Keep warm workspaces on Kubernetes

A Kubernetes runner keeps a warm workspace as an image, because its Jobs share no disk and every
cluster can pull an image.

1. Name a repository for the images, and set the volume size if the default is too small:

   ```yaml
   warm_workspaces: true
   kubernetes:
     warm_repository: registry.example.com/jidoka-warm
     volume_size: 4Gi
   ```

   Use a repository in the same registry as the runner image if you can. The registry then shares
   the runner image's layers, and the runner does not copy them.
2. Make the repository private, and let only the runner push to it.
3. Let the runner pull and push in `warm_repository` and pull the runner image. The runner signs in
   as `docker` does, from `config.json` in `DOCKER_CONFIG` or `~/.docker`.
4. For a runner in the cluster, mount a Secret that holds a `config.json`, and set `DOCKER_CONFIG`
   to its directory.
5. Let the nodes pull from the repository, as they pull the runner image.
6. Set a retention rule on the repository. The runner deletes no image.

## Build the warm workspaces again

A runner builds a new warm workspace by itself when the setup file, a key file or the runner's image
changes. A local runner does not see a new version of a tool that the setup uses, such as Node.js.
After you upgrade such a tool, remove `data_directory/warm/`, and the next runs build again.

## Reference

### `.jidoka/setup.yaml`

| Key | Value |
| --- | --- |
| `run` | The setup, a shell script. It must not be empty |
| `key` | Optional. Up to 32 files whose content decides when the warm workspace is stale, each a path from the repository's root such as `go.sum` |

### Runner settings

| Key | Meaning |
| --- | --- |
| `warm_workspaces` | Keep a warm workspace for each project. Default `false` |
| `kubernetes.warm_repository` | The image repository where a Kubernetes runner keeps warm workspaces |
| `kubernetes.volume_size` | The limit of the workspace and of the home of each run, each on its own. Default 2 GiB |

### First lines of a run

```text
Warm workspace 3f2a91c from main@1a2b3c4 (built in 2m10s)
Warm workspace 3f2a91c from main@1a2b3c4 (kept from an earlier run)
No warm workspace 3f2a91c: the setup left changes git does not ignore, such as dist/app.js. Add what it makes to .gitignore. The run starts empty.
```

## How it works

### Where a runner keeps warm workspaces

A local or Docker runner keeps one warm workspace for each project in `data_directory/warm/`. A
Docker runner keeps the warm workspaces of each image apart, by the image's name and ID. After you
change the image, the runner builds again. It removes the old image's warm workspaces when it next
starts. A local runner keeps one set. A Kubernetes runner keeps them as images in
`warm_repository`.

### The key

The control plane reads `.jidoka/setup.yaml` only at the tip of the repository's default branch. A
job's branch or a pull request never chooses the setup that its own run starts from. For each run
on a runner that keeps warm workspaces, the control plane sends three things:

- the setup script
- the commit that it read the script at
- a key: a hash of the repository, the setup file and the blob of each file that `key` lists

The key decides when a runner builds:

- A commit that changes the setup file or a key file changes the key. The runner then builds a new
  warm workspace at that commit, and removes the project's old one.
- Any other commit keeps the key, and the runner uses the warm workspace that it kept.
- A key file that the commit does not have counts as well, so adding a lockfile changes the key. A
  path that names a directory counts as a missing file.

### How a runner builds a warm workspace

A run that comes with a key that the runner keeps nothing for builds the warm workspace before its
first step. The runner does these things in order:

1. It clones the repository at the tip of the default branch with the run's token, as
   `jidoka checkout` does.
2. It runs the setup in the workspace, in the run's own isolation. The setup gets no forge token and
   none of the variables in `env`.
3. It checks what the setup left. `git status` must show nothing. No file may hold the run's token
   or the value of a variable in `env`.

A local runner runs the setup in the run's sandbox and as its step user. A Docker runner runs it in
a container of its image, with the same hardening as a run's container. Two runs that need the same
new warm workspace at once build it once. The second run waits for the build, and starts from a
copy of it.

### What a run gets

Each run gets its own copy of the warm workspace and its home. The runner copies with `cp -c` on
macOS and `cp --reflink=auto` on Linux. A file system such as APFS, Btrfs or XFS can clone files.
There, a copy shares the warm workspace's blocks until a run changes a file. What a run changes
never reaches the warm workspace or a later run. No step ever gets the warm workspace itself.

### Warm workspaces on Kubernetes

A Kubernetes runner builds and uses an image in these stages:

1. The runner creates a Job for the setup, under gVisor and behind the egress proxy, as a run's Job
   is. One container clones the repository through the egress proxy, which holds the run's token
   or `GH_TOKEN` from the Secret. The setup runs in the next container, which gets neither the
   token nor anything of `env` or `credentials`.
2. The runner reads what the setup left out of the Pod, and pushes it as it reads. It pushes the
   runner image with one more layer. It stores none of it on its own disk.
3. Before a run's Pod gets its request or any key of the Secret, it runs that image in a
   container. The container copies the workspace and home into the run's own volumes. The other
   containers run the runner image as always.

The image's tag is a hash of the runner image and the key, so a new runner image or a new key builds
again. Runners that share a repository and a runner image share what they built. Runs go to nodes of
the architecture that the setup ran on.

## Limits

- **A run never needs a warm workspace**: a run never fails because of its warm workspace. When the
  setup fails, or what it left does not pass the checks, the runner keeps nothing. The run then
  starts with an empty workspace, as on a runner that keeps none.
- **No setup**: a run also starts empty when the repository has no setup file, and when the file
  does not parse. An unknown key, an empty `run`, more than 32 files in `key` and a `key` path
  outside the repository each stop it from parsing.
- **Slow forge**: a run also starts empty when the forge does not answer within 5 seconds. The
  control plane's log says why.
- **Eval jobs**: the runs of an [eval job](evals.md) start empty, without the warm workspace. The
  warm workspace is built at the tip of the default branch, which may hold the change that the
  replayed job made.
- **Kubernetes images**: a run whose image is gone, or that its node cannot pull, starts cold. A
  setup that outgrows `volume_size` leaves the run cold. Raise `volume_size` when a project's
  dependencies need more.
- **Kubernetes is untested**: Jidoka has not yet built or pulled a warm workspace's image on a real
  cluster.
- **Who chooses what runs start from**: an image holds the project's source, and a run starts from
  whatever the tag holds, so keep `warm_repository` private. What the setup can reach is in
  [Security](runner-security.md#warm-workspaces).
