# 0033: Kubernetes runners keep no warm workspaces

*   **Status:** Accepted. Supersedes [0023](0023-warm-workspaces-on-kubernetes-are-images.md), and amends
    [0028](0028-a-kubernetes-runner-registers-each-run-with-the-clusters-proxy.md) on one point: a runner registers only runs
*   **Date:** 2026-12-23
*   **Issue:** [#677](https://github.com/LeonBerner/jidoka/issues/677)

## Context

[ADR 0023](0023-warm-workspaces-on-kubernetes-are-images.md) kept the warm workspaces of a Kubernetes
runner as images in a registry of the operator. This only made the start of a run faster, and it
needed all of this:

- A second kind of Job, with three containers of its own, cloned the repository and ran the setup.
- A second kind of registration with the egress proxy gave the clone a password that its setup must
  never see ([ADR 0028](0028-a-kubernetes-runner-registers-each-run-with-the-clusters-proxy.md)).
- The runner needed push access to a registry, and a registry library with its dependencies.
- Whoever could push to that registry chose what the runs of a project start from.

The local and Docker runners do the same work with one store on their own disk.

## Decision

- **A Kubernetes runner keeps no warm workspace.** Each of its runs starts with an empty workspace.
- **The setting fails at the start.** A Kubernetes runner with `warm_workspaces: true` does not start,
  and the error says that it does not support the setting. A setting with no effect would hide that
  runs start cold.
- **The runner registers only runs with the egress proxy**, one at a time. Each registration still
  comes before the run's Job, and the runner still removes it after the Job is gone.
- **Local and Docker runners keep their warm workspaces**, with no change.
- **`kubernetes.volume_size` stays**, because it limits the volumes of each run.

## Alternatives

- **Keep the images.** The start of a run is faster. But each change to the runner, to the proxy or to
  the run request must then also work for the build.
- **A volume for each project.** It needs a storage class that many nodes can mount at once, which
  ADR 0023 rejected for that reason.

## Consequences

- A run on Kubernetes clones its repository and installs its dependencies each time.
- A team that needs a fast start can use a Docker runner.
- The runner needs no access to a registry. Only the nodes pull the runner image.
- Images that an older runner pushed stay in the registry until a person deletes them.
