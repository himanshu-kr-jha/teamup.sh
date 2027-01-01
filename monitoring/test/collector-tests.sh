#!/usr/bin/env bash
#
# Checks the collector's configuration and runs its unit tests
# (monitoring/collector/tests.yaml) in the pinned Vector image, with Docker.
#
#   monitoring/test/collector-tests.sh
set -euo pipefail
cd "$(dirname "$0")/../collector"
IMAGE="$(sed -n 's/^    image: \(timberio\/vector:.*\)$/\1/p' ../../docker-compose.prod.yml)"
[ -n "$IMAGE" ] || { echo "no Vector image in docker-compose.prod.yml" >&2; exit 1; }
run() {
  docker run --rm -v "$PWD:/etc/vector:ro" \
    -e VECTOR_DANGEROUSLY_ALLOW_ENV_VAR_INTERPOLATION=true \
    -e TEAMUP_MONITOR_URL=https://monitor.example.com -e TEAMUP_MONITOR_ORG=org \
    -e TEAMUP_MONITOR_USER=u -e TEAMUP_MONITOR_TOKEN=t -e TEAMUP_MONITOR_PROJECT=teamup \
    -e TEAMUP_MONITOR_COMPANY=acme -e TEAMUP_MONITOR_HOST=teamup.acme.test \
    -e TEAMUP_MONITOR_REDACT=on "$IMAGE" "$@"
}
run validate --no-environment /etc/vector/vector.yaml /etc/vector/logs-on.yaml
run validate --no-environment /etc/vector/vector.yaml /etc/vector/logs-off.yaml
run test /etc/vector/vector.yaml /etc/vector/logs-on.yaml /etc/vector/tests.yaml
