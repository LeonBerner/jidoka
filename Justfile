set shell := ["bash", "-euo", "pipefail", "-c"]

# A race-built process sleeps a second before it exits. The tests run their own
# binary as a fake kubectl, docker and sandbox, once per call.
export GORACE := env("GORACE", "atexit_sleep_ms=0")

# docs/development.md says why the race detector leaves out the core of SQLite.
race_flags := "'-gcflags=modernc.org/...=-d=checkptr=0' '-gcflags=modernc.org/sqlite/lib=-race=false -d=checkptr=0'"

# Regenerate the typed queries from internal/*/queries and the Go and TypeScript code from the protobuf contract in api/.
generate:
    cd internal/controlplane/web && npm ci
    scripts/generate.sh

frontend:
    cd internal/controlplane/web && npm ci && npm run build

build: frontend
    mkdir -p bin
    go build -tags webapp -o bin/jidoka ./cmd/jidoka

# Start the local control plane.
control-plane: build
    ./bin/jidoka init "${JIDOKA_DIR:-../jidoka-dev}" > /dev/null
    cd "${JIDOKA_DIR:-../jidoka-dev}" && "$OLDPWD/bin/jidoka" start

# Start a local runner.
runner: build
    cd "${JIDOKA_DIR:-../jidoka-dev}" && "$OLDPWD/bin/jidoka" runner start

# Start the local control plane and a runner together.
local: build
    #!/usr/bin/env bash
    set -euo pipefail

    cleanup() {
        trap - EXIT INT TERM
        while IFS= read -r child_pid; do
            kill "$child_pid" 2>/dev/null || true
        done < <(jobs -pr)
        wait 2>/dev/null || true
    }
    trap cleanup EXIT
    trap 'exit 130' INT TERM

    # Jidoka runs from its config directory. init keeps files that exist.
    directory=${JIDOKA_DIR:-../jidoka-dev}
    jidoka="$PWD/bin/jidoka"
    "$jidoka" init "$directory" >/dev/null
    cd "$directory"
    "$jidoka" start &
    control_plane_pid=$!
    "$jidoka" runner start &
    runner_pid=$!

    status=0
    while true; do
        if ! kill -0 "$control_plane_pid" 2>/dev/null; then
            wait "$control_plane_pid" || status=$?
            break
        fi
        if ! kill -0 "$runner_pid" 2>/dev/null; then
            wait "$runner_pid" || status=$?
            break
        fi
        sleep 1
    done
    exit "$status"

# Run the Go tests with the race detector, as the Linux tests of CI do.
test:
    GOFLAGS="{{race_flags}}" go test -race ./...

# Warn about text that breaks the rules of docs/writing.md. It never fails.
prose:
    go run ./internal/tools/prose

# Run the tests of one tier of scripts/test-tiers.txt. docs/development.md says what each tier may do.
test-unit:
    go test -short $(awk '$1 == "unit" { print "./" $2 }' scripts/test-tiers.txt)

test-contract:
    GOFLAGS="{{race_flags}}" go test -race $(awk '$1 == "contract" { print "./" $2 }' scripts/test-tiers.txt)

test-e2e:
    GOFLAGS="{{race_flags}}" go test -race $(awk '$1 == "e2e" { print "./" $2 }' scripts/test-tiers.txt)

# The formal checks of Jidoka's own core. Each is a skill in .jidoka/verify/<name>/SKILL.md whose
# command runs it. A Go check's recipe fails when its test did not run at all.

# Search event sequences against the real jobs.Decide.
verify-jobs-decide:
    go test ./internal/jobs -run '^TestDecideHoldsOnEveryBoundedSequence$' -count=1 -v | awk '{ print } /^--- PASS: TestDecideHoldsOnEveryBoundedSequence / { ran = 1 } END { exit !ran }'

# Search pull request histories against the real merge rule.
verify-merge-rule:
    go test ./internal/ship ./internal/engine -run '^TestMergeRule' -count=1 -v | awk '{ print } /^--- PASS: TestMergeRule/ { ran = 1 } END { exit !ran }'

# Run each formal check, or each one named, and show that it fails on every mutant in its mutants/ folder.
verify-mutants *checks:
    scripts/verify-mutants.sh {{checks}}

# Screenshot every web screen against fixtures and run Hallmark's sloplint.
e2e:
    cd internal/controlplane/web && npm ci && npm run e2e

# Take local web screenshot baselines, and rewrite the site's pictures.
e2e-update:
    cd internal/controlplane/web && npm ci && npm run e2e:update

# Download the web screenshot baselines of main.
e2e-baselines:
    cd internal/controlplane/web && npm run e2e:baselines

# Serve the public site, and reload it on each change.
site:
    cd site && npm ci --ignore-scripts && npm run dev

# Build the public site into site/dist, and check its links and its rules.
site-build:
    cd site && npm ci --ignore-scripts && npm run build

# Build the public site, and run Hallmark's sloplint over its pages. It needs Chrome.
site-sloplint: site-build
    cd site && npm run sloplint

# Build the public site, and check the Lighthouse scores of its landing page and a long guide. It needs Chrome.
site-lighthouse: site-build
    cd site && npm run lighthouse

staticcheck_version := "v0.8.2"

staticcheck:
    go run honnef.co/go/tools/cmd/staticcheck@{{staticcheck_version}} ./...

format-check:
    files="$(gofmt -l cmd internal)"; test -z "$files" || { printf '%s\n' "$files"; exit 1; }

check:
    python3 -m unittest discover -s scripts -p 'test_*.py'
    just generate
    cd internal/controlplane/web && npm ci && npm test && npm run build
    cd site && npm ci --ignore-scripts && npm test && npm run build
    just format-check
    just prose
    python3 -m unittest discover -s deploy/kubernetes -p 'test_*.py'
    go vet ./...
    just staticcheck
    go test ./...
    go test -count=1 ./internal/archtest
    go build ./...
