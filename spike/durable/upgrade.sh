#!/usr/bin/env bash
# A gate waits on binary A, which is killed; binary B, built from the same code with a
# different hash, resumes it. Once with a fixed application version, once with DBOS's
# default (the binary's hash). SQLite only: the question is DBOS's, not the database's.
set -uo pipefail
cd "$(dirname "$0")"
tmp=$(mktemp -d)
go build -o "$tmp/a" . && go build -ldflags "-X main.build=b" -o "$tmp/b" .
for version in fixed binary; do
  dir=$(mktemp -d)
  [ "$version" = binary ] && export SPIKE_VERSION=binary || unset SPIKE_VERSION
  "$tmp/a" dbos sqlite start "$dir" >"$dir/start.log" 2>&1 &
  pid=$!
  until grep -q '^waiting' "$dir/start.log" 2>/dev/null; do sleep 0.05; done
  sleep 1.5; kill -9 "$pid"; wait "$pid" 2>/dev/null
  "$tmp/b" dbos sqlite resume "$dir" >"$dir/resume.log" 2>&1
  echo "version=$version exit=$? outcome=$(cat "$dir/outcome" 2>/dev/null | tr '\n' ' ')$(tail -1 "$dir/resume.log")"
done
