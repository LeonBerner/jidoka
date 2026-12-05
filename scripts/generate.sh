#!/usr/bin/env bash
# Regenerates everything derived from api/jidoka/v1: the Go messages and Connect
# handlers next to the protos, and the TypeScript client in the web app.
# Needs `npm ci` in internal/controlplane/web first, for buf and protoc-gen-es.
set -euo pipefail

cd "$(dirname "$0")/.."
export PATH="$PWD/internal/controlplane/web/node_modules/.bin:$PATH"

# Start from nothing, so a deleted proto leaves no stale output behind.
rm -rf api/jidoka/v1/jidokav1connect internal/controlplane/web/src/gen
rm -f api/jidoka/v1/*.pb.go
buf lint
buf generate
