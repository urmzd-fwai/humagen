#!/bin/sh
# The load test (internal/e2e TestLoad): REPLICAS humagen servers on one
# Postgres with a fake model, and PEOPLE people, each driving one open
# console's traffic, for DURATION. It writes a Markdown report and exits
# non-zero when a threshold is passed. docs/guides/develop.md#load-test.
#
#   scripts/load.sh                                   # 20 people, 2 replicas, 2m
#   PEOPLE=200 REPLICAS=2 DURATION=5m scripts/load.sh
#   HUMAGEN_E2E_POSTGRES_URL=postgres://... scripts/load.sh   # your own Postgres
#   STATE=memory REPLICAS=1 scripts/load.sh           # no Docker: one process, stores in memory
#
# Every HUMAGEN_LOAD_* variable is passed through: thresholds, message and
# search rates, the fake model's answer time, the pool size, the seed.
set -eu
cd "$(dirname "$0")/.."
GO=${GO:-go}
export HUMAGEN_LOAD_PEOPLE="${PEOPLE:-${HUMAGEN_LOAD_PEOPLE:-20}}"
export HUMAGEN_LOAD_REPLICAS="${REPLICAS:-${HUMAGEN_LOAD_REPLICAS:-2}}"
export HUMAGEN_LOAD_DURATION="${DURATION:-${HUMAGEN_LOAD_DURATION:-2m}}"
export HUMAGEN_LOAD_REPORT="${REPORT:-${HUMAGEN_LOAD_REPORT:-$PWD/bin/load-report.md}}"

# What this script starts or builds, it removes: the Postgres container
# (with its volume) and the binary.
container='' built=''
cleanup() {
	[ -z "$container" ] || docker rm -f -v "$container" >/dev/null 2>&1 || true
	[ -z "$built" ] || rm -rf "$built"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

if [ "${STATE:-postgres}" != memory ] && [ -z "${HUMAGEN_E2E_POSTGRES_URL:-}" ]; then
	port=${PG_PORT:-55442}
	name=humagen-load-pg-$port
	container=$name
	# --rm also removes the image's anonymous volume when the container goes.
	docker run -d --rm --name "$name" -e POSTGRES_PASSWORD=pg -p "127.0.0.1:$port:5432" \
		pgvector/pgvector:pg17 -c max_connections=400 >/dev/null
	until docker exec "$name" pg_isready -U postgres >/dev/null 2>&1; do sleep 1; done
	export HUMAGEN_E2E_POSTGRES_URL="postgres://postgres:pg@127.0.0.1:$port/postgres?sslmode=disable"
fi
if [ "${STATE:-postgres}" = memory ]; then
	unset HUMAGEN_E2E_POSTGRES_URL
fi

if [ -z "${HUMAGEN_E2E_BIN:-}" ]; then
	built=$(mktemp -d)
	bin=$built/humagen
	$GO build -o "$bin" ./cmd/humagenctl
	export HUMAGEN_E2E_BIN="$bin"
fi

# Not exec: the trap above cleans up when the test ends.
# No -race: the driver's own speed is part of what is measured.
$GO test ./internal/e2e/ -run '^TestLoad$' -count=1 -v -timeout 3h
