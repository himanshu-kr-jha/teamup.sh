#!/bin/bash
# Starts this runner's own Docker engine, registers the runner once (the
# registration is kept in /actions-runner, a volume), and runs it.
set -euo pipefail
# A runner stopped by `docker stop` leaves the engine's pid files behind, and
# the engine refuses to start again while they are there.
rm -f /var/run/docker.pid /var/run/docker/containerd/containerd.pid /run/containerd/containerd.pid
dockerd --host=unix:///var/run/docker.sock --storage-driver=overlay2 >/var/log/dockerd.log 2>&1 &
for i in $(seq 1 60); do docker info >/dev/null 2>&1 && break; sleep 1; done
docker info >/dev/null
if [ ! -f /actions-runner/.runner ]; then
  cp -a /opt/runner-dist/. /actions-runner/
  cd /actions-runner
  ./config.sh --unattended --url "$RUNNER_URL" --token "$RUNNER_TOKEN" \
    --name "$RUNNER_NAME" --labels teamup-msi --no-default-labels --replace --work _work
fi
cd /actions-runner
# Leftovers from a job that was cut off: containers and networks it made.
docker ps -aq | xargs -r docker rm -f >/dev/null 2>&1 || true
docker network prune -f >/dev/null 2>&1 || true
exec ./run.sh
