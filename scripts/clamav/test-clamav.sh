#!/usr/bin/env bash
#
# Starts the virus scanner the tests run against: clamd and clamav-milter
# from the same pinned image as production, with TeamUp's own configuration
# and only the one test signature (.scratch/mail/spec.md, section 11, "How
# the tests run ClamAV"). scripts/test-services.sh and CI's Go job both use it.
#
#   scripts/clamav/test-clamav.sh
#
# Read from the environment:
#   CLAMAV_CONTAINER   the container's name
#   CLAMAV_NETWORK     a docker network to join, where the mail engine is (optional):
#                      the engine reaches the milter there as <name>:7357
#   CLAMAV_PORTS       the published ports, "CLAMD MILTER", bound to 127.0.0.1
#
# No signatures are ever downloaded. The image's own start script fetches the
# whole official database when /var/lib/clamav has no main.cvd, and changes
# the owner of that directory, which a read-only mount refuses; so the
# container is started with a command of its own instead, which runs clamd
# and the milter with the production configuration files and the test
# database mounted read-only at /var/lib/clamav.
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
IMAGE=clamav/clamav:1.4.7_base@sha256:6a9f4d117ac4a9714276effa0ef72e9569c70960c3c97a290d891832f02685c7
NAME="${CLAMAV_CONTAINER:?set CLAMAV_CONTAINER}"
read -r CLAMD MILTER <<<"${CLAMAV_PORTS:?set CLAMAV_PORTS}"

say() { printf '%s\n' "$*"; }
running() { [ "$(docker inspect -f '{{.State.Running}}' "$NAME" 2>/dev/null)" = "true" ]; }

# What the container runs: clamd, then the milter once clamd's socket is
# there (the milter gives up on a clamd that does not answer), then the two
# logs, so docker logs shows them. A container started again still has the
# socket of its last run, which would start the milter too early.
START='install -d -o clamav -g clamav /run/clamav
rm -f /tmp/clamd.sock
clamd &
i=0
until [ -S /tmp/clamd.sock ]; do
  i=$((i + 1))
  if [ "$i" -gt 300 ]; then echo "clamd did not start" >&2; cat /var/log/clamav/clamd.log >&2; exit 1; fi
  sleep 0.2
done
clamav-milter
exec tail -n +1 -F /var/log/clamav/clamd.log /var/log/clamav/milter.log'

# Kept where it lasts, so the container starts again after a reboot even
# when this checkout is gone.
CONFIG_DIR="${XDG_CACHE_HOME:-$HOME/.cache}/teamup-tests/$NAME"
mkdir -p "$CONFIG_DIR/db"
cp "$HERE/clamd.conf" "$HERE/clamav-milter.conf" "$CONFIG_DIR/"
rm -f "$CONFIG_DIR"/db/*
cp "$HERE"/test-db/* "$CONFIG_DIR/db/"
chmod 755 "$CONFIG_DIR" "$CONFIG_DIR/db"
chmod 644 "$CONFIG_DIR"/*.conf "$CONFIG_DIR"/db/*

# A container made from another image, start, ports, network, configuration or database is made
# again, so a test never runs against a scanner production does not have.
VERSION="$(printf '%s\n%s %s\n' "$START" "$CLAMAV_PORTS" "${CLAMAV_NETWORK:-}" | cat - "$HERE/clamd.conf" "$HERE/clamav-milter.conf" "$HERE"/test-db/* | sha256sum | cut -c1-16) $IMAGE"
if docker inspect "$NAME" >/dev/null 2>&1 &&
  [ "$(docker inspect -f '{{index .Config.Labels "teamup.version"}}' "$NAME" 2>/dev/null)" != "$VERSION" ]; then
  docker rm -f "$NAME" >/dev/null
  say "  $NAME made again, from the current configuration"
fi

network=()
[ -n "${CLAMAV_NETWORK:-}" ] && network=(--network "$CLAMAV_NETWORK")

# start_or_create starts the stopped container, or makes it with the
# arguments given. A host port it publishes can be taken for a moment (a
# passing outgoing connection on a CI runner): that is waited out, about half
# a minute at most, as scripts/test-services.sh's ensure() does; any other
# failure ends the run and says why.
start_or_create() {
  local attempt out
  for attempt in 1 2 3 4 5 6; do
    if docker inspect "$NAME" >/dev/null 2>&1; then
      out="$(docker start "$NAME" 2>&1 >/dev/null)" && { say "  $NAME started"; return 0; }
    else
      out="$(docker run -d --name "$NAME" "$@" 2>&1 >/dev/null)" && { say "  $NAME created"; return 0; }
    fi
    case "$out" in
      *"address already in use"* | *"port is already allocated"* | *"failed to bind"*) ;;
      *) say "$NAME could not start: $out" >&2; exit 1 ;;
    esac
    [ "$attempt" -lt 6 ] || break
    say "  $NAME: a port it publishes is taken; trying again"
    sleep $((attempt * 2))
  done
  say "$NAME could not start: a port it publishes stays taken (see who holds it with lsof -i or ss -ltnup): $out" >&2
  exit 1
}

if running; then
  say "  $NAME already running"
else
  start_or_create "${network[@]}" --label "teamup.version=$VERSION" \
    -v "$CONFIG_DIR/clamd.conf:/etc/clamav/clamd.conf:ro" \
    -v "$CONFIG_DIR/clamav-milter.conf:/etc/clamav/clamav-milter.conf:ro" \
    -v "$CONFIG_DIR/db:/var/lib/clamav:ro" \
    -p "127.0.0.1:$CLAMD:3310" -p "127.0.0.1:$MILTER:7357" \
    --entrypoint /sbin/tini "$IMAGE" -- /bin/sh -c "$START"
fi

# clamd with one signature answers within a second or two.
for _ in $(seq 1 60); do
  if [ "$(docker exec "$NAME" sh -c 'printf PING | nc localhost 3310' 2>/dev/null)" = "PONG" ] &&
    docker exec "$NAME" sh -c 'netstat -ltn | grep -q ":7357 "' 2>/dev/null; then
    say "  $NAME ready: clamd at 127.0.0.1:$CLAMD, the milter at 127.0.0.1:$MILTER"
    exit 0
  fi
  sleep 1
done
say "the virus scanner did not become ready; see: docker logs $NAME" >&2
docker logs --tail 50 "$NAME" >&2 || true
exit 1
