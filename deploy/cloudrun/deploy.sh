#!/usr/bin/env bash
# Reference deployment script for building a team config image and deploying
# Jidoka's control plane to Google Cloud Run.
#
# Required environment variables:
#   PROJECT_ID       GCP project ID
#   REGION           GCP region (e.g. us-central1)
#   TAG              Immutable image tag (e.g. git SHA or release tag)
#
# Optional environment variables:
#   SERVICE          Cloud Run service name (default: jidoka)
#   AR_REPO          Artifact Registry repository name (default: jidoka)
#   CLOUDSQL_INSTANCE  Cloud SQL connection name (PROJECT:REGION:INSTANCE);
#                    omit when connecting over TLS to Neon/RDS/Supabase
#   BOOTSTRAP_ADMIN  One-time initial admin by GitHub user ID (e.g. github-id:583231)
#   NO_DEFAULT_URI   Set to 1 after mapping a custom domain to disable *.run.app
#   LOAD_BALANCER    Set to 1 when an external Application Load Balancer fronts
#                    the service, so that only it and the VPC reach the service
#                    (--ingress=internal-and-cloud-load-balancing). Leave it
#                    unset for the run.app URL or a Cloud Run domain mapping,
#                    which need --ingress=all.
#   SECRET_VERSION   Secret Manager version pin (default: latest; pin an integer
#                    in production for strict rollback determinism)

set -euo pipefail

: "${PROJECT_ID:?PROJECT_ID is required}"
: "${REGION:?REGION is required}"
: "${TAG:?TAG is required}"

SERVICE="${SERVICE:-jidoka}"
AR_REPO="${AR_REPO:-jidoka}"
SECRET_VERSION="${SECRET_VERSION:-latest}"
IMAGE="${REGION}-docker.pkg.dev/${PROJECT_ID}/${AR_REPO}/control-plane:${TAG}"
INGRESS=all
if [[ "${LOAD_BALANCER:-0}" == "1" ]]; then
  INGRESS=internal-and-cloud-load-balancing
fi

echo "==> Building and pushing ${IMAGE}"
docker build --platform linux/amd64 -t "${IMAGE}" .
docker push "${IMAGE}"

secrets=(
  "DATABASE_URL=jidoka-database-url:${SECRET_VERSION}"
  "GITHUB_OAUTH_CLIENT_ID=jidoka-github-oauth-client-id:${SECRET_VERSION}"
  "GITHUB_OAUTH_CLIENT_SECRET=jidoka-github-oauth-client-secret:${SECRET_VERSION}"
  "/secrets/github-app.pem=jidoka-github-app-key:${SECRET_VERSION}"
)

deploy_args=(
  "--project=${PROJECT_ID}"
  "--image=${IMAGE}"
  "--region=${REGION}"
  "--allow-unauthenticated"
  "--min-instances=1"
  "--max-instances=1"
  "--no-cpu-throttling"
  "--cpu=1"
  "--memory=512Mi"
  "--timeout=120"
  "--ingress=${INGRESS}"
  "--set-secrets=$(IFS=,; echo "${secrets[*]}")"
)

if [[ -n "${CLOUDSQL_INSTANCE:-}" ]]; then
  deploy_args+=("--add-cloudsql-instances=${CLOUDSQL_INSTANCE}")
fi

if [[ -n "${BOOTSTRAP_ADMIN:-}" ]]; then
  deploy_args+=("--set-env-vars=JIDOKA_BOOTSTRAP_ADMIN=${BOOTSTRAP_ADMIN}")
fi

if [[ "${NO_DEFAULT_URI:-0}" == "1" ]]; then
  deploy_args+=("--no-default-uri")
fi

echo "==> Deploying ${SERVICE} to Cloud Run (${REGION})"
gcloud run deploy "${SERVICE}" "${deploy_args[@]}"
