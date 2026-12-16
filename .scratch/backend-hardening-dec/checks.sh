#!/usr/bin/env bash
# Acceptance checks for the backend hardening batch (spec.md in this folder)
# that are about files rather than behaviour: docs, scripts, CI, nginx, helm.
#
#   .scratch/backend-hardening-dec/checks.sh          # every check
#   .scratch/backend-hardening-dec/checks.sh 13.2     # one criterion
#   RUN_LINT=1 .scratch/backend-hardening-dec/checks.sh 12.1   # the slow lint run
#
# Each check prints PASS, FAIL or SKIP with its criterion id; the script exits
# non-zero when any check fails. Run from anywhere inside the repository.
set -uo pipefail
cd "$(git rev-parse --show-toplevel)"

only="${1:-}"
failed=0

result() { # id status message
  printf '%-5s %-4s %s\n' "$1" "$2" "$3"
  [ "$2" = FAIL ] && failed=1
  return 0
}
want() { [ -z "$only" ] || [ "$only" = "$1" ]; }

# check ID DESCRIPTION COMMAND... : PASS when the command succeeds.
check() {
  local id="$1" what="$2"
  shift 2
  want "$id" || return 0
  local out
  if out="$("$@" 2>&1)"; then
    result "$id" PASS "$what"
  else
    result "$id" FAIL "$what"
    [ -n "$out" ] && printf '%s\n' "$out" | head -20 | sed 's/^/        /'
  fi
}

none() { # fails, printing the matches, when the pipeline finds anything
  local found
  found="$(eval "$1")"
  [ -z "$found" ] || { printf '%s\n' "$found"; return 1; }
}

# ── 2.5 every caller passes an org ────────────────────────────────────────
check 2.5 "SendToUser and DisplayName are always called with an org" \
  none "grep -rn 'SendToUser(ctx, [a-zA-Z.]*\.String()\|DisplayName(ctx, [a-z]*)' internal"

# ── 3.5 helm routes metrics to a port of its own ──────────────────────────
if want 3.5; then
  if command -v helm >/dev/null 2>&1; then
    check 3.5 "helm ServiceMonitor scrapes port: metrics" \
      bash -c "helm template helm/teamup --set monitoring.serviceMonitor.enabled=true | grep -q 'port: metrics'"
  else
    result 3.5 SKIP "helm is not installed; the CI helm job runs it"
  fi
  check 3.5 "the CI helm job runs the port: metrics check" \
    grep -q "port: metrics" .github/workflows/ci.yml
fi

# ── 3.6 README no longer lists /metrics as a known gap ────────────────────
check 3.6 "README Known gaps has no /metrics row" \
  none "awk '/^### Known gaps/{on=1;next} /^### /{on=0} on' README.md | grep -n 'metrics'"

# ── 5.7 every TEAMUP_ENV a file sets is an accepted value ─────────────────
check 5.7 "TEAMUP_ENV is only development, test or production" \
  none "grep -rhn 'TEAMUP_ENV[=:]' docker-compose*.yml helm .env.example web/e2e scripts .github | grep -vE 'TEAMUP_ENV[=:] *\"?(development|test|production|\{\{)'"

# ── 6.4 / 6.5 / 6.6 OIDC leftovers ────────────────────────────────────────
check 6.4 "web/e2e/run.sh exports no OIDC setup variables" \
  none "grep -n 'TEAMUP_SETUP_OIDC\|TEAMUP_SETUP_GOOGLE\|TEAMUP_SETUP_ENTRA\|TEAMUP_SETUP_CUSTOM' web/e2e/run.sh"
check 6.4 ".env.example has no TEAMUP_SETUP_OIDC_PROVIDER" \
  none "grep -n 'TEAMUP_SETUP_OIDC_PROVIDER' .env.example"
check 6.4 "the provisioning scripts post no step 3" \
  none "grep -n 'step3' scripts/new-server.sh scripts/create-org.sh"
check 6.5 "the web app has no login(provider)" \
  none "grep -rn 'auth/login/\${provider}\|login: (provider' web/src"
check 6.6 "docs/DEPLOYMENT.md does not ask for an identity provider" \
  none "grep -n 'A provider has to be selected\|Leave the provider as it is\|OIDC is a stub' docs/DEPLOYMENT.md"

# ── 11.5 / 11.6 refresh lifetime documented ───────────────────────────────
for f in docs/DEPLOYMENT.md .env.example helm/teamup/values.yaml; do
  check 11.5 "$f names TEAMUP_REFRESH_TOKEN_TTL" grep -q "TEAMUP_REFRESH_TOKEN_TTL" "$f"
done
check 11.5 "docs/DEPLOYMENT.md says the refresh lifetime is an idle limit" grep -qi "idle" docs/DEPLOYMENT.md
check 11.5 "docs/ARCHITECTURE.md states the token lifetimes and the reuse grace" \
  bash -c "grep -q '15 minutes' docs/ARCHITECTURE.md && grep -qi 'grace' docs/ARCHITECTURE.md && grep -q 'TEAMUP_REFRESH_TOKEN_TTL' docs/ARCHITECTURE.md"
check 11.6 "the platform map says 30 days for the refresh token" grep -q "30d\|30 days" .scratch/teamup-platform/map.md

# ── 12 golangci-lint blocks ───────────────────────────────────────────────
if want 12.1; then
  if [ "${RUN_LINT:-}" = 1 ]; then
    check 12.1 "golangci-lint v2.15.0 finds 0 issues on the whole tree" \
      go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0 run ./...
  else
    result 12.1 SKIP "set RUN_LINT=1 to run golangci-lint over the whole tree (slow)"
  fi
fi
check 12.2 "make lint-go judges the whole tree (no --new-from-rev)" \
  none "grep -n 'new-from-rev' Makefile"
check 12.3 "the CI lint job runs golangci-lint" \
  bash -c "grep -q 'golangci/golangci-lint-action@[0-9a-f]\{40\}' .github/workflows/ci.yml"
check 12.3 "no only-new-issues anywhere in the workflows" \
  none "grep -rn 'only-new-issues' .github/workflows"
check 12.6 "every //nolint added since af62e5d names its linter and a reason" \
  none "git diff af62e5d -- '*.go' | grep '^+' | grep '//nolint' | grep -vE '//nolint:[a-z]+.*//'"

# ── 13 call.signaling removed ─────────────────────────────────────────────
check 13.2 "HandleCallSignaling, TypeCallSignaling, CallSignalingPayload and 'call.signaling' are gone" \
  none "grep -rn 'HandleCallSignaling\|TypeCallSignaling\b\|CallSignalingPayload\|'\''call.signaling'\''' cmd internal pkg web/src"
check 13.2 "call.signaling.relay is still there" grep -rq "call.signaling.relay" pkg web/src
check 13.4 "docs/ARCHITECTURE.md has no WS call signalling stub row" \
  none "grep -n 'WS call signalling' docs/ARCHITECTURE.md"

# ── 14 correlation ids ────────────────────────────────────────────────────
if want 14.4; then
  proxies="$(grep -c 'proxy_pass' nginx.conf)"
  ids="$(grep -c 'X-Request-ID \$request_id' nginx.conf)"
  if [ "$ids" = "$proxies" ] && [ "$proxies" -gt 0 ]; then
    result 14.4 PASS "nginx sets X-Request-ID on every proxied location ($ids of $proxies)"
  else
    result 14.4 FAIL "nginx sets X-Request-ID on $ids of $proxies proxied locations"
  fi
  check 14.4 "the noquery log format carries \$request_id" \
    bash -c "awk '/log_format noquery/,/;/' nginx.conf | grep -q 'request_id'"
fi
check 14.5 "WithCorrelationID has a caller outside the tests" \
  bash -c "grep -rn 'WithCorrelationID(' internal cmd | grep -v _test | grep -v 'func WithCorrelationID' | grep -q ."

# ── 15 README and ARCHITECTURE up to date ─────────────────────────────────
check 15.1 "every stub the docs mention is one still true (thumbnails, PWA offline, recording)" \
  none "grep -n 'stub\|Stub' README.md docs/ARCHITECTURE.md | grep -viE 'thumbnail|pwa|offline|recording'"
check 15.2 "no file:line references to main.go, auth.go or routes.go" \
  none "grep -nE 'main\.go:[0-9]+|auth\.go:[0-9]+|routes\.go:[0-9]+' docs/ARCHITECTURE.md README.md"
check 15.3 "no line claims typing, rate limits, multipart, guests, AI or threads are missing" \
  none "grep -niE 'typing|rate limit|multipart|guest|AI features|Threads' README.md docs/ARCHITECTURE.md | grep -iE 'no typing|no login rate limit|not built|fictional|is a stub|no thread endpoint|nothing in the UI'"

exit "$failed"
