# Releasing to GKE

`deploy/kubernetes/deploy.py` updates a running GKE installation to new, digest-pinned
control-plane and runner images. It takes a backup first and verifies the release before
starting work again.

```sh
python3 deploy/kubernetes/deploy.py \
  --context <kube-context> \
  --control-plane <registry>/control-plane@sha256:<digest> \
  --runner <registry>/runner@sha256:<digest> \
  --revision <full git commit SHA>
```

Only digest-pinned images are accepted. By default the disk snapshot is a Kubernetes
VolumeSnapshot, which needs this snapshot class applied once:

```yaml
apiVersion: snapshot.storage.k8s.io/v1
kind: VolumeSnapshotClass
metadata:
  name: jidoka-state-retain
driver: pd.csi.storage.gke.io
deletionPolicy: Retain
```

Add `--snapshot-backend gcloud` to take the snapshot with your existing Google Cloud access
instead. That mode needs no snapshot class and verifies the snapshot is `READY`.

## What it does

1. Refuses to start while runs are queued or running, or Jobs remain. Retry when idle.
2. Stops the runner, then the one Recreate control plane, and waits for their Pods. It never
   forces deletion.
3. Mounts the existing PVC in a temporary non-root Pod with no service-account token, and
   makes an integrity-checked SQLite backup under
   `/var/lib/jidoka/deployments/<release>/`.
4. Creates a retained disk snapshot of the whole runtime and waits for `readyToUse=true`
   before changing anything.
5. Updates the agent image in the runner's ConfigMap, removes the temporary Pod, and rolls out
   the proxy and control plane.
6. Checks that `/healthz` reports this release and that saved jobs survived, then starts
   the runner.

It writes a release record (`release.json` by default, set with `--output`) with the source
revision, current and previous digests, snapshot name and preserved job count.
Snapshots use `Retain` and must be managed separately for cost and retention. The same-disk
SQLite copy is useful for recovery but is not the independent backup; the completed disk
snapshot is.

## First deployment

`deploy.py` only updates images. Before the first release, apply
`deploy/kubernetes/control-plane-gke` once and create the Secrets listed in
[Runners](../runners.md#running-the-runner-in-the-cluster). Put `config.yaml` and the factory
directory on the state volume, with `listen` on a Pod address such as `0.0.0.0:7341`. A Pod
address is not loopback, so `config.yaml` also needs `server.public_url` or
`auth.allow_token_only_public: true`, or the control plane refuses to start.

## Failure and rollback

A deployment that is busy fails before stopping the app. Retry when idle. A failure after
shutdown leaves the owner stopped rather than automatically running an older binary against
changed state. Inspect the error, Deployment, temporary Pod and snapshot. Never start a second
owner or discard unpublished work to repair a release.

The snapshot and release record identify the previous image and state. Restoring an older
image without matching state is unsafe after a database migration. Use a restored PVC when a
state rollback is needed. Do not delete the live PVC as a rollback step.

`deploy.py` patches the live image digests. The checked-in GKE overlay is the bootstrap
baseline, not a continuously updated release ledger. Reapplying that overlay can roll the app
back; use the digests in the release record for later updates.

There is no public ingress. Use an authenticated Kubernetes port-forward to port 7341.
