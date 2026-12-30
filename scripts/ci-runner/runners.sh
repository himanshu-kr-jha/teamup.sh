#!/bin/bash
# TeamUp CI runners on this machine. Usage:
#   ./runners.sh build              build the image
#   ./runners.sh up N TOKEN         start runners msi-01..msi-N (TOKEN only needed the first time)
#   ./runners.sh status             list them
#   ./runners.sh down               stop them (registrations and caches are kept)
# Touches only containers and volumes named teamup-ci-*.
set -euo pipefail
cd "$(dirname "$0")"
IMG=teamup-ci-runner:2.339.1
case "${1:-}" in
  build) docker build -t "$IMG" . ;;
  up)
    n=$2; token=${3:-none}
    for i in $(seq 1 "$n" | xargs printf "%02d "); do
      name=teamup-ci-msi-$i
      docker inspect "$name" >/dev/null 2>&1 && { docker start "$name" >/dev/null; echo "$name started"; continue; }
      docker run -d --name "$name" --hostname "msi-$i" --privileged --restart unless-stopped \
        --cpus 6 --memory 10g --memory-swap 10g --pids-limit 8192 --shm-size 2g \
        -e RUNNER_URL=https://github.com/himanshu-kr-jha/teamup.sh -e RUNNER_TOKEN="$token" -e RUNNER_NAME="msi-$i" \
        -v "teamup-ci-msi-$i-runner:/actions-runner" -v "teamup-ci-msi-$i-docker:/var/lib/docker" \
        "$IMG" >/dev/null
      echo "$name created"
    done ;;
  status) docker ps -a --filter name=teamup-ci-msi --format '{{.Names}}\t{{.Status}}' ;;
  down) docker ps -q --filter name=teamup-ci-msi | xargs -r docker stop ;;
  *) sed -n 2,8p "$0"; exit 1 ;;
esac
