#!/usr/bin/env bash
#
# Starts the mail engine the tests run against: Stalwart, from the same pinned
# image as production, on the test Postgres (.scratch/mail/spec.md, "How the
# tests run Stalwart"). scripts/test-services.sh and CI's Go job both use it.
#
#   scripts/stalwart/test-engine.sh
#
# Read from the environment:
#   STALWART_CONTAINER   the container's name
#   STALWART_NETWORK     a docker network to join, where Mailpit is (optional)
#   STALWART_PG_HOST     Postgres as the container reaches it, and its port
#   STALWART_PG_PORT
#   STALWART_RELAY       Mailpit's SMTP as the container reaches it (host:port):
#                        every message the engine sends out goes there
#   STALWART_PORTS       the published ports, "HTTP SMTP SUBMISSION SUBMISSIONS IMAPS"
#   STALWART_SECRET      teamup-engine's password (default stalwart-test)
#   STALWART_BLOB_URL    MinIO as the container reaches it, such as http://minio:9000:
#                        the engine keeps message bodies there, in
#   STALWART_BLOB_BUCKET (default teamup-files-test) under mail/, as production
#                        keeps them in the Drive bucket, signing in with
#   STALWART_BLOB_KEY    and STALWART_BLOB_SECRET (default minioadmin, minioadmin)
#
# The database stalwart_test must exist; the caller makes it, and the bucket
# is made here when missing. The engine's own self-signed certificate serves
# TLS, which only the test helpers trust.
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
IMAGE=stalwartlabs/stalwart:v1.3.2@sha256:387e8b7a1ff8b51356c67b7f9df2e4832d6f9015ed17237324a5d0207619028a
NAME="${STALWART_CONTAINER:?set STALWART_CONTAINER}"
SECRET="${STALWART_SECRET:-stalwart-test}"
read -r HTTP SMTP SUB SUBS IMAPS <<<"${STALWART_PORTS:?set STALWART_PORTS}"
RELAY_HOST="${STALWART_RELAY%:*}"
RELAY_PORT="${STALWART_RELAY##*:}"
API="http://127.0.0.1:$HTTP"
BLOB_URL="${STALWART_BLOB_URL:?set STALWART_BLOB_URL}"
BLOB_BUCKET="${STALWART_BLOB_BUCKET:-teamup-files-test}"
BLOB_KEY="${STALWART_BLOB_KEY:-minioadmin}"
BLOB_SECRET="${STALWART_BLOB_SECRET:-minioadmin}"
MC_IMAGE=cgr.dev/chainguard/minio-client@sha256:8dc1dceb7371c9091b17b450e4da67a492f6de3a22d716af14888a7d8597457e

say() { printf '%s\n' "$*"; }

running() { [ "$(docker inspect -f '{{.State.Running}}' "$NAME" 2>/dev/null)" = "true" ]; }

wait_ready() {
  # The first start on an empty database makes its tables, which takes a
  # minute or more on a small machine.
  for _ in $(seq 1 150); do
    if [ "$(curl -s -o /dev/null -w '%{http_code}' "$API/healthz/ready")" = 200 ]; then
      return 0
    fi
    sleep 2
  done
  say "the mail engine did not become ready; see: docker logs $NAME" >&2
  docker logs --tail 50 "$NAME" >&2 || true
  exit 1
}

# jmap sends one JMAP request as teamup-engine and prints the answer.
jmap() {
  curl -sf -u "teamup-engine:$SECRET" -H 'Content-Type: application/json' "$API/jmap/" \
    -d "{\"using\":[\"urn:ietf:params:jmap:core\",\"urn:stalwart:jmap\"],\"methodCalls\":$1}"
}

network=()
[ -n "${STALWART_NETWORK:-}" ] && network=(--network "$STALWART_NETWORK")

# The bucket the engine keeps message bodies in, made beside the engine so it
# reaches MinIO the same way.
docker run --rm "${network[@]}" --add-host host.docker.internal:host-gateway \
  -e MC_HOST_t="${BLOB_URL%%://*}://$BLOB_KEY:$BLOB_SECRET@${BLOB_URL#*://}" \
  "$MC_IMAGE" mb --ignore-existing "t/$BLOB_BUCKET" >/dev/null

# A container from before the engine kept its blobs in the bucket has no keys
# for it: it is made again, on the same database.
if running && ! docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$NAME" | grep -q '^TEAMUP_BLOB_ACCESS_KEY='; then
  docker rm -f "$NAME" >/dev/null
  say "  $NAME made again, with the bucket's keys"
fi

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
  docker rm -f "$NAME" >/dev/null 2>&1 || true
  # Kept where it lasts, so the container starts again after a reboot.
  CONFIG_DIR="${XDG_CACHE_HOME:-$HOME/.cache}/teamup-tests/$NAME"
  mkdir -p "$CONFIG_DIR"
  sed -e "s/__PG_HOST__/${STALWART_PG_HOST:?set STALWART_PG_HOST}/" -e "s/__PG_PORT__/${STALWART_PG_PORT:?set STALWART_PG_PORT}/" \
    "$HERE/test-config.json" >"$CONFIG_DIR/config.json"
  chmod 755 "$CONFIG_DIR"
  chmod 644 "$CONFIG_DIR/config.json"
  start_or_create "${network[@]}" --add-host host.docker.internal:host-gateway \
    -e STALWART_RECOVERY_ADMIN="teamup-engine:$SECRET" \
    -e TEAMUP_BLOB_ACCESS_KEY="$BLOB_KEY" -e TEAMUP_BLOB_SECRET_KEY="$BLOB_SECRET" \
    -v "$CONFIG_DIR/config.json:/etc/stalwart/config.json:ro" \
    -p "127.0.0.1:$HTTP:8080" -p "127.0.0.1:$SMTP:25" -p "127.0.0.1:$SUB:587" \
    -p "127.0.0.1:$SUBS:465" -p "127.0.0.1:$IMAPS:993" \
    "$IMAGE"
fi
wait_ready

# Every message the engine sends out goes to Mailpit, so no test mail ever
# leaves the machine: a relay route, and the outbound strategy sending all
# outside mail by it.
routes="$(jmap '[["x:MtaRoute/get",{"ids":null,"properties":["name"]},"0"]]')"
if ! grep -q '"name":"test-mailpit"' <<<"$routes"; then
  jmap "[[\"x:MtaRoute/set\",{\"create\":{\"r\":{\"@type\":\"Relay\",\"name\":\"test-mailpit\",\"host\":\"$RELAY_HOST\",\"port\":$RELAY_PORT,\"implicitTls\":false,\"auth\":{\"@type\":\"None\"},\"description\":\"Tests: everything to Mailpit\"}}},\"0\"]]" >/dev/null
  say "  $NAME sends everything to Mailpit at $STALWART_RELAY"
fi
jmap "[[\"x:MtaOutboundStrategy/set\",{\"update\":{\"singleton\":{\"route\":{\"match\":{\"0\":{\"if\":\"is_local_domain(rcpt_domain)\",\"then\":\"'local'\"}},\"else\":\"'test-mailpit'\"}}}},\"0\"]]" >/dev/null

# A message a test marks with the header "X-Teamup-Test: spam" or "ham" gets
# that verdict from the engine's own spam filter, whatever the internet's DNS
# says of its sender: a rule and two scores the test configuration adds, so
# the spam tests never depend on the world (.scratch/mail/spec.md, "How the
# tests run Stalwart").
rules="$(jmap '[["x:SpamRule/get",{"ids":null,"properties":["name"]},"0"]]')"
if ! grep -q '"name":"TEAMUP_TEST_VERDICT"' <<<"$rules"; then
  jmap '[["x:SpamTag/set",{"create":{"s":{"@type":"Score","tag":"TEAMUP_TEST_SPAM","score":50},"h":{"@type":"Score","tag":"TEAMUP_TEST_HAM","score":-50}}},"0"],["x:SpamRule/set",{"create":{"r":{"@type":"Header","name":"TEAMUP_TEST_VERDICT","description":"Tests: the verdict a test message asks for","enable":true,"priority":5000,"condition":{"match":{"0":{"if":"name_lower == '"'"'x-teamup-test'"'"' && contains(value_lower, '"'"'spam'"'"')","then":"'"'"'TEAMUP_TEST_SPAM'"'"'"},"1":{"if":"name_lower == '"'"'x-teamup-test'"'"' && contains(value_lower, '"'"'ham'"'"')","then":"'"'"'TEAMUP_TEST_HAM'"'"'"}},"else":"false"}}}},"1"]]' >/dev/null
  say "  $NAME takes a test message's spam verdict from its X-Teamup-Test header"
fi

# Every test talks to the engine from this one machine, so the engine's own
# limit on one sender's address (5 connections a second) would refuse tests
# that only happen to run at once. The test configuration switches that one
# throttle off; every other limit, and TeamUp's own daily cap, stay as in
# production.
ip_throttle="$(jmap '[["x:MtaInboundThrottle/get",{"ids":null},"0"]]' |
  python3 -c 'import json,sys; print(" ".join(t["id"] for t in json.load(sys.stdin)["methodResponses"][0][1]["list"] if t.get("description") == "Sender IP throttle" and t.get("enable")))')"
for id in $ip_throttle; do
  jmap "[[\"x:MtaInboundThrottle/set\",{\"update\":{\"$id\":{\"enable\":false}}},\"0\"]]" >/dev/null
  say "  $NAME does not limit how often this machine connects"
done

# Submission on 587, which the engine has no listener for by default, and
# message bodies in the bucket under mail/, as production declares them
# (internal/mailhost, Apply). The engine takes either only when it starts
# again, so one restart covers both.
restart=
listeners="$(jmap '[["x:NetworkListener/get",{"ids":null,"properties":["name"]},"0"]]')"
if ! grep -q '"name":"submission"' <<<"$listeners"; then
  jmap '[["x:NetworkListener/set",{"create":{"l":{"name":"submission","bind":{"[::]:587":true},"protocol":"smtp","useTls":true,"implicitTls":false}}},"0"]]' >/dev/null
  restart=1
fi
blobs="$(jmap '[["x:BlobStore/get",{"ids":["singleton"]},"0"]]')"
if ! grep -q "\"bucket\":\"$BLOB_BUCKET\"" <<<"$blobs" || ! grep -q "\"url\":\"$BLOB_URL\"" <<<"$blobs" || ! grep -q "\"variableName\":\"TEAMUP_BLOB_SECRET_KEY\"" <<<"$blobs"; then
  jmap "[[\"x:BlobStore/set\",{\"update\":{\"singleton\":{\"@type\":\"S3\",\"bucket\":\"$BLOB_BUCKET\",\"keyPrefix\":\"mail/\",\"region\":{\"@type\":\"Custom\",\"region\":\"us-east-1\",\"url\":\"$BLOB_URL\"},\"accessKeyId\":{\"@type\":\"EnvironmentVariable\",\"variableName\":\"TEAMUP_BLOB_ACCESS_KEY\"},\"secretKey\":{\"@type\":\"EnvironmentVariable\",\"variableName\":\"TEAMUP_BLOB_SECRET_KEY\"}}}},\"0\"]]" >/dev/null
  restart=1
fi
if [ -n "$restart" ]; then
  docker restart "$NAME" >/dev/null
  wait_ready
  say "  $NAME listens for submission on 587 and keeps message bodies in $BLOB_BUCKET under mail/"
fi
jmap '[["x:Action/set",{"create":{"a":{"@type":"ReloadSettings"}}},"0"]]' >/dev/null
say "  $NAME ready at $API"
