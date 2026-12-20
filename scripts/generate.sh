#!/usr/bin/env bash
# Needs `npm ci` in internal/controlplane/web first, for buf and protoc-gen-es.
set -euo pipefail

cd "$(dirname "$0")/.."
export PATH="$PWD/internal/controlplane/web/node_modules/.bin:$PATH"
shopt -s nullglob

# Start from nothing, so a deleted query leaves no stale output behind.
rm -rf internal/*/internal/sqlitedb internal/*/internal/postgresdb internal/*/*/internal/sqlitedb internal/*/*/internal/postgresdb
go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1 generate
for sqlite in internal/*/internal/sqlitedb internal/*/*/internal/sqlitedb; do
  go run ./internal/tools/sqlcshare "$sqlite" "${sqlite%sqlitedb}postgresdb"
done

# Start from nothing, so a deleted proto leaves no stale output behind.
rm -rf api/jidoka/v1/jidokav1connect api/jidoka/v1/jidokav1mcp internal/controlplane/web/src/gen
rm -f api/jidoka/v1/*.pb.go
buf lint
buf generate
