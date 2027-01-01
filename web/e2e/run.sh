#!/usr/bin/env bash
# Runs the Playwright suite against a real server and a brand-new database.
#
#   web/e2e/run.sh [playwright args...]      e.g.  web/e2e/run.sh -g "Mia"
#
# Needs PostgreSQL, Redis, MinIO and LiveKit already running (docker compose up
# -d postgres redis minio livekit), and a built binary and frontend:
#   (cd web && pnpm build) && go build -o bin/teamup ./cmd/teamup
#
# Everything is overridable from the environment. The defaults match the
# throwaway containers used while the suite was written.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
PG_HOST="${E2E_PG_HOST:-localhost}"
PG_PORT="${E2E_PG_PORT:-55450}"
PG_USER="${E2E_PG_USER:-teamup}"
PG_PASSWORD="${E2E_PG_PASSWORD:-teamup}"
DB_NAME="${E2E_DB_NAME:-teamup_e2e}"
PORT="${E2E_PORT:-18321}"
REDIS_URL="${E2E_REDIS_URL:-redis://localhost:6379/9}"
LOG="${E2E_SERVER_LOG:-${TMPDIR:-/tmp}/teamup-e2e-server-$PORT.log}"

case "$DB_NAME" in
  *e2e*) ;;
  *) echo "Refusing to drop '$DB_NAME': the database name must contain 'e2e'." >&2; exit 1 ;;
esac

export PGPASSWORD="$PG_PASSWORD"
psql -h "$PG_HOST" -p "$PG_PORT" -U "$PG_USER" -d postgres -v ON_ERROR_STOP=1 -q \
  -c "DROP DATABASE IF EXISTS \"$DB_NAME\" WITH (FORCE)" -c "CREATE DATABASE \"$DB_NAME\""

# A fresh instance has nothing in Redis either: rate-limit counts, presence and
# login failures left by the last run would otherwise carry over into this one.
# Only a numbered database other than 0 is emptied, as only an e2e database is dropped.
if [[ "$REDIS_URL" =~ ^redis://([^:/@]+):([0-9]+)/([1-9][0-9]*)$ ]]; then
  if exec 3<>"/dev/tcp/${BASH_REMATCH[1]}/${BASH_REMATCH[2]}"; then
    printf 'SELECT %s\r\nFLUSHDB\r\nQUIT\r\n' "${BASH_REMATCH[3]}" >&3
    cat <&3 >/dev/null
    exec 3>&-
  fi
else
  echo "note: not emptying Redis at $REDIS_URL: name a database other than 0, e.g. redis://localhost:6379/9." >&2
fi

# For specs that need to look at or move rows the UI cannot (psql is already required above).
export E2E_DATABASE_URL="postgres://$PG_USER:$PG_PASSWORD@$PG_HOST:$PG_PORT/$DB_NAME?sslmode=disable"
export E2E_PORT="$PORT"
# Seed ids for the specs to read, one file per database and port: a run against
# another database once overwrote a shared file under a run in progress, whose
# specs then used people that were not in its organization.
export E2E_STATE_FILE="${E2E_STATE_FILE:-${TMPDIR:-/tmp}/teamup-e2e-state-$DB_NAME-$PORT.json}"
export TEAMUP_OUTBOUND_ALLOW="127.0.0.1,::1,localhost"
export TEAMUP_PORT="$PORT" TEAMUP_BASE_URL="http://localhost:$PORT" TEAMUP_ENV=development TEAMUP_METRICS_ADDR=127.0.0.1:0 TEAMUP_LOG_LEVEL=${E2E_LOG_LEVEL:-info}
export TEAMUP_DATABASE_URL="postgres://$PG_USER:$PG_PASSWORD@$PG_HOST:$PG_PORT/$DB_NAME?sslmode=disable"
export TEAMUP_REDIS_URL="$REDIS_URL"
export TEAMUP_MINIO_ENDPOINT="${E2E_MINIO_ENDPOINT:-localhost:9000}" TEAMUP_MINIO_ACCESS_KEY=minioadmin TEAMUP_MINIO_SECRET_KEY=minioadmin
export TEAMUP_MINIO_BUCKET="${E2E_MINIO_BUCKET:-teamup}" TEAMUP_MINIO_SECURE=false
export TEAMUP_LIVEKIT_URL="${E2E_LIVEKIT_URL:-http://localhost:7880}" TEAMUP_LIVEKIT_API_KEY=devkey TEAMUP_LIVEKIT_API_SECRET=devsecret
# The recorder (scripts/test-services.sh runs <prefix>-egress) shares this
# machine's network, so it uploads to MinIO where this server does; each
# organization still turns recording on.
export TEAMUP_RECORDING_ENABLED=true
export TEAMUP_AUTH_SECRET="e2e-secret-e2e-secret-e2e-secret-0123456789" TEAMUP_INSECURE_COOKIES=true
export TEAMUP_AUTO_SETUP=true TEAMUP_SETUP_ORG_NAME="E2E Org" TEAMUP_SETUP_ORG_SUBDOMAIN=e2e
export TEAMUP_SETUP_ADMIN_NAME="Olivia Owner" TEAMUP_SETUP_ADMIN_EMAIL=owner@e2e.test TEAMUP_SETUP_ADMIN_PASSWORD="Owner-pass-12345"
# Google Calendar sync, against the fake Google that meetings.y-gcal.spec.ts runs on this port.
export E2E_GOOGLE_PORT="${E2E_GOOGLE_PORT:-18091}"
export TEAMUP_GCAL_CLIENT_ID=e2e-gcal TEAMUP_GCAL_CLIENT_SECRET=e2e-gcal-secret TEAMUP_GCAL_TOKEN_KEY=e2e-gcal-token-key-0123456789
export TEAMUP_GCAL_ENDPOINT="http://127.0.0.1:$E2E_GOOGLE_PORT"
# GitHub, faked by meetings.y-github.spec.ts on this port.
export E2E_GITHUB_PORT="${E2E_GITHUB_PORT:-18092}"
export TEAMUP_GITHUB_WEB_URL="http://127.0.0.1:$E2E_GITHUB_PORT" TEAMUP_GITHUB_API_URL="http://127.0.0.1:$E2E_GITHUB_PORT"
# Bitbucket, faked by meetings.y-bitbucket.spec.ts on this port.
export E2E_BITBUCKET_PORT="${E2E_BITBUCKET_PORT:-18093}"
export TEAMUP_BITBUCKET_WEB_URL="http://127.0.0.1:$E2E_BITBUCKET_PORT" TEAMUP_BITBUCKET_API_URL="http://127.0.0.1:$E2E_BITBUCKET_PORT"
# Addresses for field work, faked by meetings.y-attendancerules.spec.ts on this
# port; nothing listens otherwise, and check-ins carry coordinates only.
export E2E_GEOCODER_PORT="${E2E_GEOCODER_PORT:-18094}"
export TEAMUP_GEOCODER_URL="http://127.0.0.1:$E2E_GEOCODER_PORT"
# Phones, faked by meetings.y-push.spec.ts on this machine: the only push service it may deliver to.
export TEAMUP_PUSH_SERVICE_HOSTS=127.0.0.1
# TeamUp Mail, against the test engine scripts/test-services.sh starts, and
# DNS answered by cmd/fakedns, which the mail specs fill through its API.
# Without the engine (run.sh alone, outside the test services) mail stays
# "not installed", as on a server that never turned it on.
# E2E_MAIL_OFF=1 starts the server as one without the engine, for
# meetings.y-mailoff.spec.ts (Mail off: no Mail screens, Mail routes answer 404).
if [ -n "${E2E_MAIL_OFF:-}" ]; then
  unset TEAMUP_TEST_STALWART_URL TEAMUP_MAIL_DNS_SERVERS
fi
if [ -n "${TEAMUP_TEST_STALWART_URL:-}" ]; then
  export TEAMUP_MAIL_ENGINE_URL="$TEAMUP_TEST_STALWART_URL" TEAMUP_MAIL_ENGINE_SECRET="$TEAMUP_TEST_STALWART_SECRET"
  export TEAMUP_MAIL_EVENTS_URL="http://host.docker.internal:$PORT/internal/mail/events" TEAMUP_MAIL_EVENTS_SECRET=e2e-mail-events-secret
  export TEAMUP_MAIL_HOSTNAME=mail.e2e.test TEAMUP_PUBLIC_IP=192.0.2.10
  export TEAMUP_MAIL_DNS_SERVERS="127.0.0.1:${E2E_FAKEDNS_PORT:?}" TEAMUP_MAIL_DEFAULT_ROUTE="${TEAMUP_TEST_STALWART_ROUTE:-test-mailpit}"
  export TEAMUP_MAIL_SUBMISSION="$TEAMUP_TEST_STALWART_SUBMISSION"
  # "Test sending" greets at Mailpit's SMTP, so it says open here.
  export TEAMUP_MAIL_PORT25_PROBE="127.0.0.1:${E2E_MAILPIT_SMTP_PORT:?}"
fi
# The test services' virus scanner (.scratch/mail/spec.md, section 11): clamd
# from this machine, which scans every upload and the composer's attachments.
# A file over 50 MiB is stored marked too large; that is above every file the
# other specs send (the largest is 40 MiB), so only
# meetings.y-virus-files.spec.ts, with a file just over it, sees the mark. No
# milter: Apply would put one in front of the shared test engine for all its
# mail, over the milters the Go tests scope to their own; no browser test
# needs it.
if [ -n "${TEAMUP_TEST_CLAMD:-}" ]; then
  export TEAMUP_CLAMD_ADDR="$TEAMUP_TEST_CLAMD" TEAMUP_VIRUS_SCAN_MAX_BYTES=52428800
fi
# "Turn on mailboxes" does not wait for the scanner here. It needs the milter
# configured (TEAMUP_CLAMAV_MILTER) and seen answering by the scanner's
# monitor, and this server has no milter, for the reason above: the Go tests
# that share this engine deliver mail carrying the test virus "before the
# milter was configured" (Save to Drive, forwarding), which a milter in front
# of all its mail would refuse. The monitor still looks at clamd, so
# Organization, Mail, "Virus scanning" shows it working (AV-21).
if [ -n "${TEAMUP_TEST_STALWART_URL:-}" ]; then
  export TEAMUP_MAIL_REQUIRE_SCANNER=false
fi

cd "$ROOT"
"$ROOT/bin/teamup" migrate up
# The fake DNS the mail specs fill, for as long as the run lasts.
FAKEDNS=
if [ -n "${TEAMUP_MAIL_DNS_SERVERS:-}" ]; then
  go build -o "$ROOT/bin/fakedns" ./cmd/fakedns
  "$ROOT/bin/fakedns" -dns "127.0.0.1:$E2E_FAKEDNS_PORT" -api "127.0.0.1:$E2E_FAKEDNS_API_PORT" >"${LOG%.log}-fakedns.log" 2>&1 &
  FAKEDNS=$!
fi
# The server of a run that has just ended can hold the test port for a few
# seconds, and then the server cannot listen there: "address already in use".
# That passes, so starting again a little later is the cure; anything that
# keeps the port for longer is named. (The meetings port, 18470, is below
# Linux's range for outgoing connections, so a passing connection cannot be
# what holds it, as it could when it was 55470.)
SERVER=
trap 'if [ -n "$SERVER" ]; then kill "$SERVER" 2>/dev/null || true; wait "$SERVER" 2>/dev/null || true; fi; if [ -n "$FAKEDNS" ]; then kill "$FAKEDNS" 2>/dev/null || true; fi' EXIT
for attempt in $(seq 1 10); do
  "$ROOT/bin/teamup" server >"$LOG" 2>&1 &
  SERVER=$!
  for _ in $(seq 1 60); do
    curl -fsS "http://localhost:$PORT/readyz" >/dev/null 2>&1 && break
    kill -0 "$SERVER" 2>/dev/null || break
    sleep 1
  done
  kill -0 "$SERVER" 2>/dev/null && break
  wait "$SERVER" 2>/dev/null || true
  SERVER=
  if ! grep -q "address already in use" "$LOG"; then
    echo "server exited; see $LOG" >&2
    exit 1
  fi
  echo "note: port $PORT is busy (attempt $attempt); trying again." >&2
  sleep 3
done
[ -n "$SERVER" ] || { echo "Port $PORT stayed in use; see $LOG. Stop whatever holds it, or set E2E_PORT." >&2; exit 1; }
curl -fsS "http://localhost:$PORT/readyz" >/dev/null || { echo "server never became ready; see $LOG" >&2; exit 1; }

cd "$ROOT/web"
E2E_BASE_URL="http://localhost:$PORT" npx playwright test "$@"
