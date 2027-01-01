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

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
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
MINIO_IMAGE=cgr.dev/chainguard/minio@sha256:c993248207127cc1e7d551822093bfc1c23b11b23fa27dea9b97544de95571b7
LIVEKIT_IMAGE=livekit/livekit-server:v1.14.1@sha256:d5156d09b1053fd51a11d4cb568031185813044ea6a93a19363705fa270b1b3c
MAILPIT_IMAGE=axllent/mailpit:v1.21.8
EGRESS_IMAGE=livekit/egress:v1.15.0@sha256:ac244a40268ce1dd1510fbff6eb529609ec68aceff1602343f79be8ca08c355b
# LiveKit finds Redis on this network, and hands recordings to the recorder
# (Egress) through it.
NETWORK="$PREFIX-net"
# LiveKit's and Egress's own Redis database, apart from the app's (0, and 9 for
# the browser tests, which run.sh empties).
LIVEKIT_REDIS_DB=14

say() { printf '%s\n' "$*"; }
running() { [ "$(docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null)" = "true" ]; }
exists() { docker inspect "$1" >/dev/null 2>&1; }

# Starts a stopped container, or creates it with the arguments given.
#
# A host port it publishes can be taken for a moment: on Linux, slot 0's ports
# sit in the range outgoing connections are given, and on a CI runner one
# passing through held 55464 just as LiveKit started ("failed to bind"), which
# failed the whole run before a test. That is waited out, about half a minute
# at most; the container made is started again rather than made twice. A port
# that stays taken, or any other failure, ends the run and says why.
ensure() {
  local name="$1"; shift
  local attempt out
  if running "$name"; then
    say "  $name already running"
    return 0
  fi
  for attempt in 1 2 3 4 5 6; do
    if exists "$name"; then
      out="$(docker start "$name" 2>&1 >/dev/null)" && { say "  $name started"; return 0; }
    else
      out="$(docker run -d --name "$name" "$@" 2>&1 >/dev/null)" && { say "  $name created"; return 0; }
    fi
    case "$out" in
      *"address already in use"* | *"port is already allocated"* | *"failed to bind"*) ;;
      *) say "$name could not start: $out" >&2; exit 1 ;;
    esac
    [ "$attempt" -lt 6 ] || break
    say "  $name: a port it publishes is taken; trying again"
    sleep $((attempt * 2))
  done
  say "$name could not start: a port it publishes stays taken (see who holds it with lsof -i or ss -ltnup): $out" >&2
  exit 1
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
redis:
  address: ${PREFIX}-redis:6379
  db: ${LIVEKIT_REDIS_DB}
EOF
}

# The recorder runs on this machine's network, so it reaches LiveKit, its
# media on 127.0.0.1, Redis and MinIO on their published ports, exactly as a
# browser and the server under test here do. Inside LiveKit's own network
# namespace its Chrome never reached the media on 127.0.0.1, and every test
# recording ended "Start signal not received". Its own ports differ per slot.
# cpu_cost is low so a laptop's cores never turn a test recording down.
egress_config() {
  cat <<EOF
api_key: devkey
api_secret: devsecret
ws_url: ws://127.0.0.1:${E2E_LIVEKIT_SERVICE_PORT}
insecure: true
template_port: ${E2E_EGRESS_TEMPLATE_PORT}
health_port: ${E2E_EGRESS_HEALTH_PORT}
redis:
  address: 127.0.0.1:${E2E_REDIS_SERVICE_PORT}
  db: ${LIVEKIT_REDIS_DB}
logging:
  level: info
cpu_cost:
  max_cpu_utilization: 0.95
  room_composite_cpu_cost: 0.5
  web_cpu_cost: 0.5
  track_composite_cpu_cost: 0.5
  track_cpu_cost: 0.25
EOF
}

# Joins a container to the services' network, once.
on_network() {
  docker network inspect "$NETWORK" >/dev/null 2>&1 || docker network create "$NETWORK" >/dev/null
  if ! docker inspect -f '{{json .NetworkSettings.Networks}}' "$1" | grep -q "\"$NETWORK\""; then
    docker network connect "$NETWORK" "$1"
  fi
}

# A LiveKit made before it used Redis cannot hand work to the recorder, and one
# made from another image would test a version production does not run, so
# either is made again, with the recorder.
livekit_current() {
  [ "$(docker inspect -f '{{.Config.Image}}' "$PREFIX-livekit" 2>/dev/null)" = "$LIVEKIT_IMAGE" ] &&
    docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$PREFIX-livekit" 2>/dev/null | grep -q "db: ${LIVEKIT_REDIS_DB}"
}

# A recorder made inside LiveKit's network namespace never recorded; it is made
# again on this machine's network.
egress_current() {
  [ "$(docker inspect -f '{{.HostConfig.NetworkMode}}' "$PREFIX-egress" 2>/dev/null)" = "host" ]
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
# allows more.
#
# It also never waits for the disk. Every DROP DATABASE waits for a checkpoint,
# and with each package cloning and dropping databases at once, on a busy
# machine, one checkpoint spent 177 s in fsync on 4 December and three packages
# ran out of go test's ten minutes behind it. A test database that a crash loses
# is no loss; queries behave the same either way.
#
# A container made before this keeps its old settings until they are set here
# and it is restarted, which up does under the test services' lock.
PG_MAX_CONNECTIONS=400
PG_SETTINGS=(-c max_connections="$PG_MAX_CONNECTIONS" -c fsync=off -c synchronous_commit=off -c full_page_writes=off)
pg_settings() {
  wait_for_postgres
  local conns fsync
  conns="$(docker exec "$PREFIX-pg" psql -h 127.0.0.1 -U teamup -d postgres -Atqc 'SHOW max_connections')"
  fsync="$(docker exec "$PREFIX-pg" psql -h 127.0.0.1 -U teamup -d postgres -Atqc 'SHOW fsync')"
  if [ "${conns:-0}" -lt "$PG_MAX_CONNECTIONS" ] || [ "$fsync" != "off" ]; then
    docker exec "$PREFIX-pg" psql -h 127.0.0.1 -U teamup -d postgres -q \
      -c "ALTER SYSTEM SET max_connections = $PG_MAX_CONNECTIONS" \
      -c "ALTER SYSTEM SET fsync = off" \
      -c "ALTER SYSTEM SET synchronous_commit = off" \
      -c "ALTER SYSTEM SET full_page_writes = off" >/dev/null
    docker restart "$PREFIX-pg" >/dev/null
    say "  $PREFIX-pg now allows $PG_MAX_CONNECTIONS connections and does not wait for the disk"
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

# The engine's own database, made once; the engine makes its tables in it.
stalwart_database() {
  wait_for_postgres
  if ! docker exec "$PREFIX-pg" psql -h 127.0.0.1 -U teamup -d postgres -Atqc \
    "SELECT 1 FROM pg_database WHERE datname = 'stalwart_test'" | grep -q 1; then
    docker exec "$PREFIX-pg" psql -h 127.0.0.1 -U teamup -d postgres -q -c 'CREATE DATABASE stalwart_test' >/dev/null
    say "  made the database stalwart_test"
  fi
}

up() {
  command -v docker >/dev/null || { say "Docker is needed: https://docs.docker.com/engine/install/" >&2; exit 1; }
  say "Starting the test services"
  ensure "$PREFIX-pg" -p "127.0.0.1:$E2E_PG_SERVICE_PORT:5432" \
    -e POSTGRES_USER=teamup -e POSTGRES_PASSWORD=teamup -e POSTGRES_DB=postgres "$PG_IMAGE" \
    "${PG_SETTINGS[@]}"
  pg_settings
  ensure "$PREFIX-redis" -p "127.0.0.1:$E2E_REDIS_SERVICE_PORT:6379" "$REDIS_IMAGE"
  on_network "$PREFIX-redis"
  ensure "$PREFIX-minio" -p "127.0.0.1:$E2E_MINIO_SERVICE_PORT:9000" \
    -e MINIO_ROOT_USER=minioadmin -e MINIO_ROOT_PASSWORD=minioadmin "$MINIO_IMAGE" server /data
  if exists "$PREFIX-livekit" && ! livekit_current; then
    docker rm -f "$PREFIX-egress" "$PREFIX-livekit" >/dev/null 2>&1 || true
    say "  $PREFIX-livekit made again, from $LIVEKIT_IMAGE and handing recordings to the recorder through Redis"
  fi
  # One TCP and one UDP port for media. Never publish a UDP range: Docker makes a
  # process per port, and a range of thousands takes minutes and gigabytes.
  ensure "$PREFIX-livekit" --network "$NETWORK" --add-host host.docker.internal:host-gateway \
    -p "127.0.0.1:$E2E_LIVEKIT_SERVICE_PORT:7880" \
    -p "127.0.0.1:$E2E_LIVEKIT_TCP_PORT:$E2E_LIVEKIT_TCP_PORT/tcp" -p "127.0.0.1:$E2E_LIVEKIT_UDP_PORT:$E2E_LIVEKIT_UDP_PORT/udp" \
    -e LIVEKIT_CONFIG="$(livekit_config)" "$LIVEKIT_IMAGE"
  # The recorder, for the recording specs. Headless Chrome needs SYS_ADMIN.
  if exists "$PREFIX-egress" && ! egress_current; then
    docker rm -f "$PREFIX-egress" >/dev/null 2>&1 || true
    say "  $PREFIX-egress made again, on this machine's network"
  fi
  ensure "$PREFIX-egress" --network host --cap-add SYS_ADMIN \
    -e EGRESS_CONFIG_BODY="$(egress_config)" "$EGRESS_IMAGE"
  ensure "$PREFIX-mailpit" -p "127.0.0.1:$E2E_MAILPIT_SMTP_PORT:1025" -p "127.0.0.1:$E2E_MAILPIT_API_PORT:8025" \
    "$MAILPIT_IMAGE" --smtp-auth-accept-any --smtp-auth-allow-insecure
  # TeamUp Mail's engine, on the test Postgres, sending everything it sends
  # out to Mailpit (scripts/stalwart/test-engine.sh).
  on_network "$PREFIX-pg"
  on_network "$PREFIX-mailpit"
  on_network "$PREFIX-minio"
  stalwart_database
  # The virus scanner, on the same network, where the engine reaches its
  # milter as $PREFIX-clamav:7357 when a test puts it in front of the engine.
  CLAMAV_CONTAINER="$E2E_CLAMAV_CONTAINER" CLAMAV_NETWORK="$NETWORK" \
    CLAMAV_PORTS="$E2E_CLAMD_PORT $E2E_CLAMAV_MILTER_PORT" "$ROOT/scripts/clamav/test-clamav.sh"
  STALWART_CONTAINER="$PREFIX-stalwart" STALWART_NETWORK="$NETWORK" \
    STALWART_PG_HOST="$PREFIX-pg" STALWART_PG_PORT=5432 STALWART_RELAY="$PREFIX-mailpit:1025" \
    STALWART_SECRET="$TEAMUP_TEST_STALWART_SECRET" \
    STALWART_BLOB_URL="http://$PREFIX-minio:9000" STALWART_BLOB_BUCKET="$TEAMUP_TEST_MINIO_BUCKET" \
    STALWART_PORTS="$E2E_STALWART_HTTP_PORT $E2E_STALWART_SMTP_PORT $E2E_STALWART_SUBMISSION_PORT $E2E_STALWART_SUBMISSIONS_PORT $E2E_STALWART_IMAPS_PORT" \
    "$ROOT/scripts/stalwart/test-engine.sh"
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
  for s in pg:$E2E_PG_SERVICE_PORT redis:$E2E_REDIS_SERVICE_PORT minio:$E2E_MINIO_SERVICE_PORT livekit:$E2E_LIVEKIT_SERVICE_PORT mailpit:$E2E_MAILPIT_API_PORT stalwart:$E2E_STALWART_HTTP_PORT clamav:$E2E_CLAMD_PORT; do
    name="$PREFIX-${s%%:*}"
    if running "$name"; then state="running"; else state="not running"; fi
    printf '  %-26s %-12s 127.0.0.1:%s\n' "$name" "$state" "${s##*:}"
  done
  if running "$PREFIX-egress"; then state="running"; else state="not running"; fi
  printf '  %-26s %-12s 127.0.0.1:%s\n' "$PREFIX-egress" "$state" "$E2E_EGRESS_HEALTH_PORT"
}

down() {
  say "Removing the test services"
  for s in egress stalwart clamav pg redis minio livekit mailpit; do
    docker rm -f "$PREFIX-$s" >/dev/null 2>&1 && say "  $PREFIX-$s removed" || true
  done
  docker network rm "$NETWORK" >/dev/null 2>&1 || true
}

# Sourced (by the tests), it only defines the functions above.
[ "${BASH_SOURCE[0]}" = "$0" ] || return 0

case "${1:-}" in
  up) up ;;
  status) status ;;
  migrate) migrate ;;
  down) down ;;
  *) awk 'NR==1{next} /^#/{sub(/^#[[:space:]]?/,""); print; next} {exit}' "$0"; exit 2 ;;
esac
