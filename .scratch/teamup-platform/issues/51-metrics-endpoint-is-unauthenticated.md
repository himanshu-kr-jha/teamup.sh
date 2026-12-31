# 51 — `/metrics` is served to anyone

**What to build:** Stop exposing the Prometheus endpoint publicly.

**Blocked by:** None

**Status:** resolved

- [x] Decide the mechanism: bind metrics to a separate port, require auth, or restrict by network policy
- [x] Ensure the Helm chart's default ingress does not publish it
- [ ] Add a test asserting an unauthenticated request is refused

**Type:** task

## Evidence

`/metrics` is registered at `cmd/teamup/main.go:457` and appears on the auth-skip list at `cmd/teamup/main.go:562`. Confirmed returning **200 with no credentials**.

The Helm chart's default ingress path is `/`, so a standard install publishes it to whatever the ingress is reachable from. NOTES.txt warns when a `/` path is configured, but a warning is not a control.

## Why it matters

Prometheus metrics are not neutral. The RED metrics plus the custom business metrics from ticket 10 expose active user counts, message and call volumes, and per-endpoint error rates. For a self-hosted product that is competitive and operational intelligence about the customer's own organization, readable by anyone who can reach the ingress.

It is also a reconnaissance aid: error-rate and latency histograms per route reveal which endpoints exist and which are failing.

## Direction

Serving metrics on a separate port bound to the cluster network is the usual answer and works cleanly with the `ServiceMonitor` the chart already renders — Prometheus scrapes the pod directly, so the endpoint never needs to be on the public ingress at all. That likely means the chart should stop routing it rather than the application starting to authenticate it.

Found while building the Helm chart ([[47-helm-chart-has-no-templates]]). See also [[10-observability]].

## Comments

2026-12-13, audit: partly done.
Mechanism chosen: keep it off the public edge rather than authenticate it.
nginx.conf:311 returns 404 for /metrics, /readyz and /healthz/ready, and the Helm ingress routes ingress.blockedPaths (helm/teamup/values.yaml:102-105) to a Service nothing creates (helm/teamup/templates/ingress.yaml).
Still missing: no test asserts an outside request for /metrics is refused.
The app itself still serves /metrics with no auth to anyone who reaches the port (cmd/teamup/main.go:778), so any deployment that bypasses nginx or the chart's ingress exposes it.

2026-12-13: Criteria in .scratch/backend-hardening-dec/spec.md section 3.

2026-12-13, built in the December backend hardening batch (section 3): `/metrics` is served on `TEAMUP_METRICS_ADDR` (default `127.0.0.1:9091`), not on the app port, and the Helm chart scrapes the `metrics` port.

2026-12-29, observability kit: closing.
Both open points are covered: `cmd/teamup/hardening_test.go` asserts the app port answers 404 for `/metrics` and that it is served on `TEAMUP_METRICS_ADDR`, and a new test asserts an empty `TEAMUP_METRICS_ADDR` keeps the loopback default.
With monitoring on, `docker-compose.prod.yml` sets `TEAMUP_METRICS_ADDR=0.0.0.0:9091` so the collector can scrape it on the Compose network; no port is published, so it is still not reachable from outside the server.
