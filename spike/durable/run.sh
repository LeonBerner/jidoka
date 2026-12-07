#!/usr/bin/env bash
# Runs the spike: for each engine and database, a gate that times out and a gate that
# is approved, each after the process waiting on it is killed with SIGKILL.
# Needs Docker for PostgreSQL. Prints one line per run.
set -euo pipefail
cd "$(dirname "$0")"
bin=$(mktemp -d)/durable
go build -o "$bin" .

docker rm -f durable-spike-pg >/dev/null 2>&1 || true
docker run -d --name durable-spike-pg -e POSTGRES_PASSWORD=spike -p 55432:5432 postgres:17 >/dev/null
until docker exec durable-spike-pg pg_isready -U postgres >/dev/null 2>&1; do sleep 0.5; done
sleep 1
trap 'docker rm -f durable-spike-pg >/dev/null' EXIT

field() { awk -v e="$1" '$1==e {print $2; exit}' "$2"; }
n=0
printf '%-6s %-9s %-8s %-6s %9s %12s %12s %s\n' engine db scenario rep ready_ms past_dl_ms approve_ms outcome
for rep in 1 2 3; do
  for engine in dbos river; do
    for db in sqlite postgres; do
      for scenario in timeout approve; do
        n=$((n + 1))
        dir=$(mktemp -d)
        export SPIKE_PG="postgres://postgres:spike@localhost:55432/postgres?sslmode=disable"
        if [ "$db" = postgres ]; then
          docker exec durable-spike-pg psql -qU postgres -c "CREATE DATABASE s$n" >/dev/null
          export SPIKE_PG="postgres://postgres:spike@localhost:55432/s$n?sslmode=disable"
        fi
        "$bin" "$engine" "$db" start "$dir" >"$dir/start.log" 2>&1 &
        pid=$!
        until grep -q '^waiting' "$dir/start.log" 2>/dev/null; do sleep 0.05; done
        sleep 1.5
        kill -9 "$pid"; wait "$pid" 2>/dev/null || true
        sleep 1
        phase=resume; [ "$scenario" = approve ] && phase=approve
        before=$(python3 -c 'import time; print(int(time.time()*1000))')
        "$bin" "$engine" "$db" "$phase" "$dir" >"$dir/resume.log" 2>&1
        ready=$(( $(field ready "$dir/resume.log") - before ))
        deadline=$(cat "$dir/deadline")
        outcome=$(awk 'NR==1 {print $1}' "$dir/outcome")
        at=$(awk 'NR==1 {print $2}' "$dir/outcome")
        lines=$(wc -l <"$dir/outcome" | tr -d ' ')
        approve=-
        [ "$scenario" = approve ] && approve=$(( at - $(field approve "$dir/resume.log") ))
        printf '%-6s %-9s %-8s %-6s %9s %12s %12s %s\n' "$engine" "$db" "$scenario" "$rep" "$ready" "$(( at - deadline ))" "$approve" "$outcome x$lines"
      done
    done
  done
done
