# 0023: Warm workspaces on Kubernetes are images

*   **Status:** Superseded by [0033](0033-kubernetes-runners-keep-no-warm-workspaces.md)
*   **Date:** 2026-12-16

## Context

A runner keeps a project's warm workspace and starts each run from a copy of it (#361). Local and
Docker runners keep it on their own disk. A Kubernetes runner's Jobs run on any node, and the
runner process shares no disk with them. The warm workspace must therefore meet three needs:

- Every node can read it.
- No run can change it.
- A cluster needs nothing special to use it.

## Decision

- **A warm workspace is the runner image with one more layer**, in a repository the operator names
  (`kubernetes.warm_repository`). Its tag is a hash of the runner image and the key.
- **The runner pushes it, not the Pod.** The setup's Pod has no registry credential and no
  Kubernetes credential. The runner reads the layer through `kubectl exec` and streams it to the
  registry, so it needs no disk for it.
- **An init container of its own runs the image and copies it** into the run's `emptyDir` volumes,
  before anything secret is in the Pod. The container that proves the network is locked down keeps
  the pinned runner image, and so does the agent container. If someone replaced the image, it
  therefore runs neither the proof nor the program that holds the run's credentials.
- **`go-containerregistry` speaks to the registry.** It signs in from the Docker configuration,
  shares layers within a registry, and streams a layer. Its in-memory registry serves the tests.
- **The registry decides how long to keep an image.** The runner deletes none, because another
  runner, or a Pod that still has to pull it, can need it.

## Alternatives

- **A read-only PersistentVolumeClaim for each key.** It needs a storage class that many nodes can
  mount at once, or CSI clones, which many clusters lack. It pulls nothing over the network.
- **The runner streams its own copy into every Pod.** It needs no registry, but each run would send
  the whole warm workspace through the Kubernetes API server.
- **An image volume.** It mounts the image without running it, but it needs a recent Kubernetes
  and support in the container runtime under gVisor.

## Consequences

- The operator provides a repository, push access for the runner and a retention rule.
- A node's first run from a new image waits for the pull. Later runs on that node find it cached.
- An image is for one architecture, so its runs go to nodes of that architecture.
- The setup shares the cluster's egress proxy with the runs
  ([ADR 0022](0022-credentials-stay-in-the-runners-proxy.md)), and that proxy cannot tell them
  apart. A setup can work out a credential's placeholder and use the credential at its hosts, but
  it never sees the credential's value.

- Whoever can push to the repository chooses what a project's runs start from.
