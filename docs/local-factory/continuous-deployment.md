# Releasing to GKE

`deploy/kubernetes/deploy.py` updates a running GKE installation to new control-plane and runner
images, pinned by digest. It takes a backup first, and it checks the release before work starts
again.

## Prepare the first deployment

`deploy.py` only updates images, so the installation must exist before the first release.

1. Apply `deploy/kubernetes/control-plane-gke` once.
2. Create the Secrets that [Runners](../runners.md#run-the-runner-in-the-cluster) lists.
3. Put `config.yaml` on the state volume. If you changed or added factory files, put the factory
   directory there too.
4. In `config.yaml`, set `listen` to a Pod address, such as `0.0.0.0:7341`.
5. Also set `auth.allow_token_only_public: true`, or set `server.public_url`. A Pod address is not
   loopback, so without one of them the control plane refuses to start.
6. If you set `server.public_url`, give the runner
   [another address](#give-the-runner-an-address-that-works).
7. Unless you will use `--snapshot-backend gcloud`, apply this snapshot class once:

   ```yaml
   apiVersion: snapshot.storage.k8s.io/v1
   kind: VolumeSnapshotClass
   metadata:
     name: tsune-state-retain
   driver: pd.csi.storage.gke.io
   deletionPolicy: Retain
   ```

### Give the runner an address that works

The runner in `deploy/kubernetes/runner-daemon` reaches the control plane at the name of its Service.
That name works while `server.public_url` is not set. With `server.public_url`, the control plane
answers 421 to the name of the Service, also when `auth.allow_token_only_public` is on.

1. Read the IP address of the Service. It stays the same until someone deletes the Service:

   ```sh
   kubectl -n tsune-system get service tsune-control-plane -o jsonpath='{.spec.clusterIP}'
   ```

2. In the ConfigMap `tsune-runner-config`, set `control_plane` to `http://<IP address>:7341`. If Pods
   can reach `server.public_url`, you can set that address instead.
3. Make the same change in your copy of `runner-daemon/resources.yaml`. The next apply then keeps it.
4. Restart the runner:

   ```sh
   kubectl -n tsune-system rollout restart deployment/tsune-runner
   ```

`deploy.py` changes only the image in this ConfigMap, so a release keeps the address.

## Release new images

1. Wait until no run is queued or running. A deployment that is busy fails before it stops the
   app.
2. Run `deploy.py` with the new images, pinned by digest:

   ```sh
   python3 deploy/kubernetes/deploy.py \
     --context <kube-context> \
     --control-plane <registry>/control-plane@sha256:<digest> \
     --runner <registry>/runner@sha256:<digest> \
     --revision <full git commit SHA>
   ```

3. Keep the release record that it writes. Later updates and rollbacks need its digests.

To take the snapshot with your existing Google Cloud access instead, add
`--snapshot-backend gcloud`. That mode needs no snapshot class, and it checks that the snapshot is
`READY`.

## Reach the web app

There is no public ingress.

1. Open an authenticated Kubernetes port-forward to port 7341.

## Roll back

Restoring an older image without the matching state is unsafe after a database migration. Never
delete the live PVC as a rollback step.

1. Read the previous image digests and the snapshot name in the release record.
2. If the rollback needs the old state too, use a PVC restored from the snapshot.

## Options

| Option | Value |
| --- | --- |
| `--context` | The kube context. Required |
| `--control-plane` | The control-plane image, pinned by digest. Required |
| `--runner` | The runner image, pinned by digest. Required |
| `--revision` | The full git commit SHA of the release. Required |
| `--output` | Where to write the release record. The default is `release.json` |
| `--snapshot-backend` | `kubernetes` takes a Kubernetes VolumeSnapshot, and is the default. `gcloud` takes a disk snapshot with your Google Cloud access |

`deploy.py` accepts only images pinned by digest.

## Release record

`deploy.py` writes the release record to the file that `--output` names. It also writes a copy
next to the SQLite backup. The record holds:

- the source revision
- the current and the previous image digests
- the snapshot name
- the number of saved jobs that the release kept

## How it works

`deploy.py` does these things, in this order:

- **Check that the installation is idle.** It refuses to start while runs are queued or running,
  or while runner Jobs remain.
- **Stop the app.** It stops the runner, then the one control plane, which uses the Recreate
  strategy. It waits for their Pods to go, and it never forces a deletion.
- **Back up the database.** It mounts the existing PVC in a temporary Pod that runs as a user
  other than root, with no service account token. It makes an SQLite backup under
  `/var/lib/tsune/deployments/<release>/`, and checks the integrity of the backup.
- **Snapshot the disk.** It creates a retained snapshot of the whole runtime disk. It waits for
  `readyToUse=true` before it changes anything.
- **Update the images.** It removes the temporary Pod and updates the agent image in the runner's
  ConfigMap. Then it rolls out the egress proxy and the control plane.
- **Check the release.** It checks that `/healthz` answers, and that `tsune version` in the same Pod
  prints this release. It also checks that the saved jobs survived. Then it starts the runner.

The snapshot is the backup that does not depend on the disk. The SQLite copy is on the same disk.
It helps with recovery, but it is not an independent backup.

`deploy.py` patches the image digests of the live installation. The checked-in GKE overlay is the
baseline for the first deployment. It is not a record of the releases since then. Reapplying that
overlay can roll the app back, so use the digests in the release record for later updates.

## Limits

- Snapshots use `Retain`. Manage them yourself for cost and retention.
- A failure after the app stops leaves the app stopped. `deploy.py` does not start an older binary
  against state that may differ now. Inspect the error, the Deployment, the temporary Pod and
  the snapshot.
- To repair a release, never start a second control plane, and never discard work that is not
  published.
