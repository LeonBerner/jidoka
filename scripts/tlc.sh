#!/usr/bin/env bash
# Runs the TLC model checker on one TLA+ spec, with the .cfg of the same name
# next to it, and fails when any action of the spec never ran: a property that
# holds only because no step reaches the states it constrains proves nothing.
#
# TLC comes from the pinned tla2tools.jar, downloaded once into the cache and
# checked against its SHA-256 on every run. Set TLA2TOOLS_JAR to use another
# copy, and JAVA_HOME when the java on PATH is not a Java 11 or later.

set -euo pipefail

version=1.7.4
sha256=936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88

spec=${1:-}
if [[ "$spec" != *.tla || ! -f "$spec" ]]; then
  echo "usage: $0 path/to/Model.tla (with Model.cfg next to it)" >&2
  exit 2
fi
config=${spec%.tla}.cfg

jar=${TLA2TOOLS_JAR:-${XDG_CACHE_HOME:-$HOME/.cache}/jidoka/tla2tools-$version.jar}
if [[ ! -f "$jar" ]]; then
  mkdir -p "$(dirname "$jar")"
  curl -fsSL --retry 3 -o "$jar.tmp" "https://github.com/tlaplus/tlaplus/releases/download/v$version/tla2tools.jar"
  mv "$jar.tmp" "$jar"
fi
if ! echo "$sha256  $jar" | shasum -a 256 -c --status; then
  echo "$jar is not tla2tools.jar $version: its SHA-256 does not match" >&2
  exit 1
fi

java=java
if [[ -n "${JAVA_HOME:-}" ]]; then
  java=$JAVA_HOME/bin/java
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

status=0
"$java" -XX:+UseParallelGC -cp "$jar" tlc2.TLC -workers auto -coverage 1 \
  -metadir "$work/states" -config "$config" "$spec" | tee "$work/log" || status=$?
if [[ "$status" -ne 0 ]]; then
  exit "$status"
fi

if ! grep -q '^<' "$work/log"; then
  echo "TLC printed no coverage, so this script cannot tell whether every action ran" >&2
  exit 1
fi

# TLC prints coverage as "<Action line ...>: distinct:total" for each action,
# and again every minute on a long run, so the last count of each one holds.
never=$(awk '
  /^<[A-Za-z_][A-Za-z0-9_]* line .*>: [0-9]+:[0-9]+$/ {
    name = substr($1, 2)
    split($NF, counts, ":")
    total[name] = counts[2]
  }
  END { for (name in total) if (total[name] == 0) print name }
' "$work/log" | sort)
if [[ -n "$never" ]]; then
  echo "TLC never ran these actions, so the properties may hold vacuously:" >&2
  echo "$never" >&2
  exit 1
fi
