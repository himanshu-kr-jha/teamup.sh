#!/usr/bin/env bash
#
# The throwaway services the Go tests and the browser tests run against.
#
#   scripts/test-services.sh up       start whatever is not running, then prepare the test database
#   scripts/test-services.sh status   say what is running and on which port
#   scripts/test-services.sh migrate  bring the test database up to the newest migration
#   scripts/test-services.sh down     stop and remove them (their data goes with them)
#
# They are plain containers named teamup-cal-test-* (or teamup-test-s<n>-* for
# TEAMUP_TEST_SLOT=n, see web/e2e/test-services.env), bound to 127.0.0.1 only,
# on the ports web/e2e/test-services.env names. They are separate from the
# development stack ./setup.sh starts, so a test run never touches your data.
#
# LiveKit posts its webhooks to the port the server under test listens on
# (E2E_PORT, 18470 in slot 0). That is fixed when the container is created, so if you
# change E2E_PORT, run `down` and `up` again. The port sits below Linux's range
# for outgoing connections (32768-60999), so no passing connection can hold it
# while the server starts; 55470, before, sometimes could, for minutes.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck disable=SC1091
. "$ROOT/web/e2e/test-services.env"

# up and migrate make the shared test database afresh: wait for anybody else
# using the services first. Already inside the lock, go straight on.
case "${1:-}" in
  up | migrate)
    if [ -z "${TEAMUP_TESTS_LOCK_HELD:-}" ]; then
      exec "$ROOT/scripts/with-test-lock.sh" "$0" "$@"
    fi
    ;;
esac

PREFIX=$E2E_SERVICES_PREFIX
# The same versions production runs, so a test cannot pass on something production does not have.
PG_IMAGE=postgres:16-alpine
REDIS_IMAGE=redis:7-alpine
MINIO_IMAGE=cgr.dev/chainguard/minio@sha256:cee9a8e35885e93f14b3cb32960e5017aff74e2adfb52ba87c65003b0163886b
LIVEKIT_IMAGE=livekit/livekit-server:v1.13.11
MAILPIT_IMAGE=axllent/mailpit:v1.21.8

say() { printf '%s\n' "$*"; }
running() { [ "$(docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null)" = "true" ]; }
exists() { docker inspect "$1" >/dev/null 2>&1; }

# Starts a stopped container, or creates it with the arguments given.
ensure() {
  local name="$1"; shift
  if running "$name"; then
    say "  $name already running"
  elif exists "$name"; then
    docker start "$name" >/dev/null && say "  $name started"
  else
    docker run -d --name "$name" "$@" >/dev/null && say "  $name created"
  fi
}

livekit_config() {
  cat <<EOF
port: 7880
rtc:
  tcp_port: ${E2E_LIVEKIT_TCP_PORT}
  udp_port: ${E2E_LIVEKIT_UDP_PORT}
  use_external_ip: false
  node_ip: 127.0.0.1
keys:
  "devkey": "devsecret"
webhook:
  api_key: "devkey"
  urls:
    - http://host.docker.internal:${E2E_PORT}/api/livekit/webhook
EOF
}

# Over TCP, not the socket: on first boot Postgres runs a temporary server on the
# socket only while it initializes, then restarts, and a check against that one
# says ready a moment too early.
wait_for_postgres() {
  for _ in $(seq 1 60); do
    docker exec "$PREFIX-pg" pg_isready -h 127.0.0.1 -U teamup -q 2>/dev/null &&
      docker exec "$PREFIX-pg" psql -h 127.0.0.1 -U teamup -d postgres -Atqc 'SELECT 1' >/dev/null 2>&1 && return 0
    sleep 1
  done
  say "Postgres did not become ready; see: docker logs $PREFIX-pg" >&2
  exit 1
}

# `go test ./...` runs a package per core at once, and on a 12-core machine the
# packages' pools, the servers some tests start and the migration tests' own
# databases together went past Postgres's default of 100 connections: whichever
# test connected last failed with "too many clients already". The test server
# allows more. A container made before this keeps its old limit until it is
# raised here and restarted, which up does under the test services' lock.
PG_MAX_CONNECTIONS=400
enough_connections() {
  wait_for_postgres
  local now
  now="$(docker exec "$PREFIX-pg" psql -h 127.0.0.1 -U teamup -d postgres -Atqc 'SHOW max_connections')"
  if [ "${now:-0}" -lt "$PG_MAX_CONNECTIONS" ]; then
    docker exec "$PREFIX-pg" psql -h 127.0.0.1 -U teamup -d postgres -q \
      -c "ALTER SYSTEM SET max_connections = $PG_MAX_CONNECTIONS" >/dev/null
    docker restart "$PREFIX-pg" >/dev/null
    say "  $PREFIX-pg now allows $PG_MAX_CONNECTIONS connections (was $now)"
    wait_for_postgres
  fi
}

# go test clones the database TEAMUP_TEST_DATABASE_URL names, so it has to exist
# and carry every migration. The migrate command lives in the binary.
#
# It is made afresh from this checkout's migrations every time. Several
# branches share these services, and two of them can each add a migration with
# the same number: migrating up from the other branch's 0055 said "already at
# version 55" and left this branch's 0055 out, so every test failed on a missing
# table. Made afresh, the database is always exactly this checkout's schema.
#
# Dropping it while another checkout's tests are cloning it would break that
# run, so up and migrate hold the test services' lock (scripts/with-test-lock.sh),
# and so do make test-go, make e2e and make check, for the tests after it.
migrate() {
  wait_for_postgres
  docker exec "$PREFIX-pg" psql -h 127.0.0.1 -U teamup -d postgres -v ON_ERROR_STOP=1 -q \
    -c 'DROP DATABASE IF EXISTS teamup_test WITH (FORCE)' -c 'CREATE DATABASE teamup_test' >/dev/null
  say "  migrating teamup_test"
  (cd "$ROOT" && TEAMUP_DATABASE_URL="$TEAMUP_TEST_DATABASE_URL" go run ./cmd/teamup migrate up 2>&1 | tail -1)
}

up() {
  command -v docker >/dev/null || { say "Docker is needed: https://docs.docker.com/engine/install/" >&2; exit 1; }
  say "Starting the test services"
  ensure "$PREFIX-pg" -p "127.0.0.1:$E2E_PG_SERVICE_PORT:5432" \
    -e POSTGRES_USER=teamup -e POSTGRES_PASSWORD=teamup -e POSTGRES_DB=postgres "$PG_IMAGE" \
    -c max_connections="$PG_MAX_CONNECTIONS"
  enough_connections
  ensure "$PREFIX-redis" -p "127.0.0.1:$E2E_REDIS_SERVICE_PORT:6379" "$REDIS_IMAGE"
  ensure "$PREFIX-minio" -p "127.0.0.1:$E2E_MINIO_SERVICE_PORT:9000" \
    -e MINIO_ROOT_USER=minioadmin -e MINIO_ROOT_PASSWORD=minioadmin "$MINIO_IMAGE" server /data
  # One TCP and one UDP port for media. Never publish a UDP range: Docker makes a
  # process per port, and a range of thousands takes minutes and gigabytes.
  ensure "$PREFIX-livekit" --add-host host.docker.internal:host-gateway \
    -p "127.0.0.1:$E2E_LIVEKIT_SERVICE_PORT:7880" \
    -p "127.0.0.1:$E2E_LIVEKIT_TCP_PORT:$E2E_LIVEKIT_TCP_PORT/tcp" -p "127.0.0.1:$E2E_LIVEKIT_UDP_PORT:$E2E_LIVEKIT_UDP_PORT/udp" \
    -e LIVEKIT_CONFIG="$(livekit_config)" "$LIVEKIT_IMAGE"
  ensure "$PREFIX-mailpit" -p "127.0.0.1:$E2E_MAILPIT_SMTP_PORT:1025" -p "127.0.0.1:$E2E_MAILPIT_API_PORT:8025" \
    "$MAILPIT_IMAGE" --smtp-auth-accept-any --smtp-auth-allow-insecure
  if [ ! -f "$ROOT/cmd/teamup/web/dist/index.html" ]; then
    # The binary embeds the web app and will not compile without it.
    say "  building the web app once, because the server embeds it"
    (cd "$ROOT" && make build-frontend >/dev/null)
  fi
  migrate
  say ""
  status
}

status() {
  for s in pg:$E2E_PG_SERVICE_PORT redis:$E2E_REDIS_SERVICE_PORT minio:$E2E_MINIO_SERVICE_PORT livekit:$E2E_LIVEKIT_SERVICE_PORT mailpit:$E2E_MAILPIT_API_PORT; do
    name="$PREFIX-${s%%:*}"
    if running "$name"; then state="running"; else state="not running"; fi
    printf '  %-26s %-12s 127.0.0.1:%s\n' "$name" "$state" "${s##*:}"
  done
}

down() {
  say "Removing the test services"
  for s in pg redis minio livekit mailpit; do
    docker rm -f "$PREFIX-$s" >/dev/null 2>&1 && say "  $PREFIX-$s removed" || true
  done
}

case "${1:-}" in
  up) up ;;
  status) status ;;
  migrate) migrate ;;
  down) down ;;
  *) awk 'NR==1{next} /^#/{sub(/^#[[:space:]]?/,""); print; next} {exit}' "$0"; exit 2 ;;
esac
