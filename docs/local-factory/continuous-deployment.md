# Releasing to GKE

`deploy/kubernetes/deploy.py` updates a running GKE installation to new, digest-pinned
control-plane and runner images. It takes a backup first, and it verifies the release before
it starts work again.

```sh
python3 deploy/kubernetes/deploy.py \
  --context <kube-context> \
  --control-plane <registry>/control-plane@sha256:<digest> \
  --runner <registry>/runner@sha256:<digest> \
  --revision <full git commit SHA>
```

The script accepts only digest-pinned images. By default, the disk snapshot is a Kubernetes
VolumeSnapshot, which needs you to apply this snapshot class once:

```yaml
apiVersion: snapshot.storage.k8s.io/v1
kind: VolumeSnapshotClass
metadata:
  name: jidoka-state-retain
driver: pd.csi.storage.gke.io
deletionPolicy: Retain
```

Add `--snapshot-backend gcloud` to take the snapshot with your existing Google Cloud access
instead. That mode needs no snapshot class, and it verifies that the snapshot is `READY`.

## What it does

1. Refuses to start while runs are queued or running, or while Jobs remain. Retry when the
   installation is idle.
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

It writes a release record (`release.json` by default, set with `--output`). The record holds
the source revision, the current and previous digests, the snapshot name and the count of
preserved jobs. Snapshots use `Retain`, so you must manage them separately for cost and
retention. The SQLite copy on the same disk is useful for recovery, but it is not the
independent backup. The completed disk snapshot is the independent backup.

## First deployment

`deploy.py` only updates images. Before the first release, apply
`deploy/kubernetes/control-plane-gke` once and create the Secrets listed in
[Runners](../runners.md#running-the-runner-in-the-cluster). Put `config.yaml` and the factory
directory on the state volume, with `listen` on a Pod address such as `0.0.0.0:7341`. A Pod
address is not loopback, so `config.yaml` also needs `server.public_url` or
`auth.allow_token_only_public: true`, or the control plane refuses to start.

## Failure and rollback

A deployment that is busy fails before it stops the app. Retry when the installation is idle.
A failure after shutdown leaves the owner stopped. The script does not automatically run an
older binary against changed state. Inspect the error, the Deployment, the temporary Pod and the
snapshot. Never start a second owner or discard unpublished work to repair a release.

The snapshot and the release record identify the previous image and state. After a database
migration, it is unsafe to restore an older image without the matching state. When you need a
state rollback, use a restored PVC. Do not delete the live PVC as a rollback step.

`deploy.py` patches the live image digests. The checked-in GKE overlay is the bootstrap
baseline, not a release ledger that is kept up to date. If you apply that overlay again, it can
roll the app back. Use the digests in the release record for later updates.

There is no public ingress. Use an authenticated Kubernetes port-forward to port 7341.
