#!/usr/bin/env bash
# Regenerates everything derived from a source of truth:
#   - the typed queries of each module, from its queries/*.sql and the goose
#     migrations, into internal/<module>/internal/{sqlitedb,postgresdb}
#   - the Go messages and Connect handlers next to the protos, the MCP tool list,
#     and the TypeScript client in the web app, from api/jidoka/v1
# Needs `npm ci` in internal/controlplane/web first, for buf and protoc-gen-es.
set -euo pipefail

cd "$(dirname "$0")/.."
export PATH="$PWD/internal/controlplane/web/node_modules/.bin:$PATH"
shopt -s nullglob

# sqlc makes one package per engine. sqlcshare then makes each postgresdb package
# share its types with the sqlitedb one next to it, so one interface fits both.
# Start from nothing, so a deleted query leaves no stale output behind.
# A module is a folder of internal/, or a folder one level down, like internal/runs/store.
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
