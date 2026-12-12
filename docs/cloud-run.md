# Cloud Run Deployment Guide

This guide deploys Jidoka's control plane as a stateless container on **Google Cloud Run** backed by **PostgreSQL** (Cloud SQL, Neon, RDS, or self-hosted), with automatic HTTPS, GCP Secret Manager, GitHub OAuth, and external dial-out runners.

## Architecture Overview

*   **Control plane on Cloud Run (`--min-instances=1 --max-instances=1 --no-cpu-throttling`):** Serves the web UI, API, MCP endpoint, the [runner protocol](runner-protocol.md), and background engine loops.
*   **PostgreSQL (`DATABASE_URL`):** Persistent storage for jobs, runs, tokens, users, invites, sessions, and `leader_leases`. SQLite is refused on Cloud Run (`K_SERVICE` set) so a misconfigured secret can never silently fall back to an ephemeral local database.
*   **Rolling deploy safety:** Cloud Run's `--max-instances=1` is per revision, so rolling deploys briefly overlap Revision `N-1` and Revision `N`. Jidoka coordinates this automatically:
    *   Default PostgreSQL pool is `MaxOpenConns=8` (`2 × 8 = 16` connections during overlap, fitting comfortably inside Cloud SQL `db-f1-micro`; override with `DATABASE_MAX_OPEN_CONNS` `1..100`).
    *   `leader_leases` guarantees only one revision runs periodic background loops (`engine.Run`, `schedule.Run`, `runLinear`, `runGitHubIssues`, `runAuthPrune`) at a time, with `<2s` handoff on clean `SIGTERM` shutdown.
    *   Startup migrations run under a session advisory lock before binding `$PORT`, so one revision migrates at a time and the other waits up to 30 seconds.
*   **External dial-out runners:** Agent runners stay on dedicated compute (Hetzner/GCE VM, Docker + gVisor, or Kubernetes) and dial Cloud Run over HTTPS using a typed `--runner` bearer token. A runner holds one stream to the control plane only when the service runs HTTP/2 end to end (`gcloud run deploy --use-http2`). Without it, Cloud Run speaks HTTP/1.1 to the container, and runners use the long-poll fallback, which still gets each run as soon as it is queued.

---

## 1. Provision PostgreSQL

Choose either **Cloud SQL for PostgreSQL** or an external managed PostgreSQL (Neon, RDS, Supabase):

### Option A: Cloud SQL (Unix socket via `--add-cloudsql-instances`)

```bash
gcloud sql instances create jidoka-pg \
  --database-version=POSTGRES_16 \
  --tier=db-f1-micro \
  --region="${REGION}"

gcloud sql databases create jidoka --instance=jidoka-pg
gcloud sql users create jidoka --instance=jidoka-pg --password="REPLACE_WITH_STRONG_PASSWORD"
```

Your `DATABASE_URL` secret uses the Cloud SQL Unix socket format (note the empty host before `/jidoka`):

```text
postgres://jidoka:REPLACE_WITH_STRONG_PASSWORD@/jidoka?host=/cloudsql/PROJECT_ID:REGION:jidoka-pg
```

### Option B: External Managed PostgreSQL (Neon / RDS / Supabase)

Jidoka configures `pgx/v5` with `QueryExecModeExec`, so it works out of the box behind **PgBouncer / Neon transaction poolers** without prepared-statement collisions:

```text
postgresql://jidoka:REPLACE_WITH_STRONG_PASSWORD@db.example.com:5432/jidoka?sslmode=verify-full
```

Jidoka refuses a database host on the network unless TLS checks its certificate: use `sslmode=verify-full`, or `verify-ca`. When the provider's CA is not in the system's trust store (RDS, for one), download it and add `&sslrootcert=/path/to/ca.pem`. A Unix socket or a loopback address, such as the Cloud SQL Auth Proxy's, needs neither.

---

## 2. Create GitHub OAuth App & GitHub App

1.  **GitHub OAuth App (human sign-in):**
    *   In GitHub Settings → Developer settings → OAuth Apps → **New OAuth App**.
    *   **Homepage URL:** `https://jidoka.example.com`
    *   **Authorization callback URL:** `https://jidoka.example.com/auth/github/callback`
    *   Save the **Client ID** and generate a **Client Secret**.
2.  **GitHub App (repository tokens & PR automation):**
    *   See [GitHub App setup](github-app.md) to create and install your Jidoka GitHub App and download its `.pem` private key.

---

## 3. Store Secrets in GCP Secret Manager

Never bake credentials into `config.yaml` or container images. Store each secret in GCP Secret Manager and grant your Cloud Run service account `roles/secretmanager.secretAccessor`:

```bash
printf '%s' "${DATABASE_URL}" | gcloud secrets create jidoka-database-url --data-file=-
printf '%s' "${GITHUB_OAUTH_CLIENT_ID}" | gcloud secrets create jidoka-github-oauth-client-id --data-file=-
printf '%s' "${GITHUB_OAUTH_CLIENT_SECRET}" | gcloud secrets create jidoka-github-oauth-client-secret --data-file=-
gcloud secrets create jidoka-github-app-key --data-file=/path/to/github-app.pem
```

Optional secrets:
*   **Webhook notifications:** `NOTIFY_WEBHOOK_URL` (e.g. Slack/Discord incoming webhook URL).
*   **Linear integration:** `LINEAR_CLIENT_ID` and `LINEAR_CLIENT_SECRET` (or `LINEAR_API_TOKEN`).

| Secret / Env | Cloud Run Flag | Required? |
| --- | --- | --- |
| `DATABASE_URL` | `--set-secrets=DATABASE_URL=jidoka-database-url:1` | Yes |
| `GITHUB_OAUTH_CLIENT_ID` | `--set-secrets=GITHUB_OAUTH_CLIENT_ID=jidoka-github-oauth-client-id:1` | Yes (GitHub OAuth) |
| `GITHUB_OAUTH_CLIENT_SECRET` | `--set-secrets=GITHUB_OAUTH_CLIENT_SECRET=jidoka-github-oauth-client-secret:1` | Yes (GitHub OAuth) |
| GitHub App private key | `--set-secrets=/secrets/github-app.pem=jidoka-github-app-key:1` | Recommended (or `GH_TOKEN`) |
| `NOTIFY_WEBHOOK_URL` | `--set-secrets=NOTIFY_WEBHOOK_URL=jidoka-notify-webhook:1` | Optional |
| `LINEAR_CLIENT_ID` / `LINEAR_CLIENT_SECRET` | `--set-secrets=...` | Optional |
| `JIDOKA_BOOTSTRAP_ADMIN` | `--set-env-vars=JIDOKA_BOOTSTRAP_ADMIN=github-id:<your GitHub user ID>` | First deploy only (inert after first login) |

> Pin integer secret versions (e.g. `:1`) in production for deterministic rollbacks.

---

## 4. Build Your Baked-Config Image & Deploy

Cloud Run deploys from **GCP Artifact Registry**. Create a small team config repository containing `config.yaml`, `factory/`, and a `Dockerfile` based on [`deploy/cloudrun/Dockerfile.example`](../deploy/cloudrun/Dockerfile.example) and [`deploy/cloudrun/config.example.yaml`](../deploy/cloudrun/config.example.yaml) (replacing `v0.2.0` with the published release tag you want):<!-- x-release-please-version -->

<!-- x-release-please-start-version -->
```dockerfile
FROM ghcr.io/leonberner/jidoka-cloudrun:v0.2.0
COPY --chmod=0644 config.yaml /srv/jidoka/config.yaml
COPY --chmod=0755 factory/ /srv/jidoka/factory/
```
<!-- x-release-please-end -->

Create an Artifact Registry repository once:

```bash
gcloud artifacts repositories create jidoka \
  --repository-format=docker \
  --location="${REGION}"
gcloud auth configure-docker "${REGION}-docker.pkg.dev"
```

Then deploy using [`deploy/cloudrun/deploy.sh`](../deploy/cloudrun/deploy.sh):

```bash
export PROJECT_ID="my-gcp-project"
export REGION="us-central1"
export TAG="$(git rev-parse --short HEAD)"
export CLOUDSQL_INSTANCE="${PROJECT_ID}:${REGION}:jidoka-pg"   # omit for Neon/RDS
export BOOTSTRAP_ADMIN="github-id:$(gh api user --jq .id)"   # your GitHub user ID

./deploy/cloudrun/deploy.sh
```

### Custom Domains & `--no-default-uri`

1.  Map your custom domain (`jidoka.example.com`) with a Cloud Run domain mapping or an external Application Load Balancer.
    *   **A domain mapping** reaches the service from the internet, like the `run.app` URL, so it needs the ingress `deploy.sh` sets by default, `all`.
    *   **An external Application Load Balancer** writes the client's address and then its forwarding rule's IP address to `X-Forwarded-For`, so add that IP address to `server.trusted_proxies`. Deploy with `LOAD_BALANCER=1`, which sets the ingress to `internal-and-cloud-load-balancing`, so no request skips the load balancer and its Cloud Armor rules.

    Jidoka reads `X-Forwarded-For` from the right, passes over each entry that is in `server.trusted_proxies`, and counts the request as the first entry that is not. Trust only the proxies' own addresses, never a range your clients also use. A client in the VPC, such as a runner VM, reaches the service through the front end, and the front end writes the client's private address. If that address is trusted, Jidoka passes over it and believes whatever the client wrote to its left. Google documents no address Cloud Run's front end connects to the container from, so the example's `server.trusted_proxies` guesses link-local (`169.254.0.0/16`), which no VPC client can send from. If the guess is wrong, every person counts as the front end, which shares one sign-in limit among everyone, and the log names the address once. Add it only if it is the front end's, which `peer` shows in the audit log, and add that one address, not its range. If Cloud Run gives the container a link-local address too, Jidoka warns at start that `169.254.0.0/16` holds an address of this machine. Only Jidoka runs in the container, and its runners run elsewhere, so no agent step can connect from that address, and the warning needs no change.
2.  Once the custom domain is active, redeploy with `NO_DEFAULT_URI=1` (`--no-default-uri`) so API bearer traffic is not also reachable on the default `*.run.app` hostname.

### Scale the API apart from the scheduler

One service runs every part of the control plane. To scale the API on its own, deploy the same image as more than one service, each with its own `--role` ([ADR 0016](adr/0016-control-plane-roles.md)):

1.  Deploy a `scheduler` service with `--args=start,--config=/srv/jidoka/config.yaml,--role=scheduler`, `--min-instances=1` and `--no-cpu-throttling`. It runs the job workflows and the background loops, and serves only `/healthz`.
2.  Deploy an `api` service with `--args=start,--config=/srv/jidoka/config.yaml,--role=api` and as many instances as you need. It serves the web UI, the API, MCP, the streams and the runner protocol.
3.  Optional: deploy a `fanout` service with `--args=start,--config=/srv/jidoka/config.yaml,--role=fanout`, and route `/api/jidoka.v1.JobService/WatchJobs` and `/api/jidoka.v1.JobService/WatchJob` to it in the load balancer's URL map.

The services tell each other what they commit over PostgreSQL `LISTEN`/`NOTIFY`. Each process holds one more connection to PostgreSQL for it. A reload would reach only the process that answers, so the control plane refuses one, from `jidoka reload` or the web app: redeploy the services to change their configuration.

---

## 5. Day-1 Bootstrap & Connecting Runners

1.  Open `https://jidoka.example.com` and click **Continue with GitHub** using the `JIDOKA_BOOTSTRAP_ADMIN` GitHub account. Jidoka atomically provisions you as the initial **Admin** and marks bootstrap complete forever.
2.  **Invite teammates:** Go to **Settings → Team** to create targeted GitHub-login or email invites (`admin`, `member`, or `viewer`).
3.  **Connect runners:** Go to **Settings → Tokens**, create a **Runner** token, and configure your external runner (VM, Docker, or Kubernetes) with:
    ```yaml
    control_plane: https://jidoka.example.com
    ```
    Runners dial out to Cloud Run over HTTPS — no inbound ports or SSH tunnels are needed on your runner hosts.

### Direct CLI Administration

`jidoka user`, `jidoka invite`, `jidoka token` and `jidoka admin` connect directly to PostgreSQL when `DATABASE_URL` is set in your environment (e.g. via Cloud SQL Auth Proxy or a one-off Cloud Run Job):

```bash
DATABASE_URL="postgres://..." jidoka user list
DATABASE_URL="postgres://..." jidoka invite create --github alice --role member
```

`jidoka reload` is VM-only. On Cloud Run, commit changes to `config.yaml` or `factory/`, build a new image tag, and deploy a new revision.
