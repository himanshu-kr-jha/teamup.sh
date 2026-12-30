# Observability kit: logs, metrics, health and alerts for every company

Status: ready-for-human
Docs: docs/MONITORING.md

## Why

The owner wants to see every company's TeamUp in one place, and hear about trouble before the company does.
There is no monitoring VM yet, so the kit is built, tested and kept ready, off by default, to be switched on any day.

## Decisions

- One self-hosted OpenObserve (free edition, single node) for all companies, on a small Arm VM, data in S3, HTTPS through nginx and Let's Encrypt.
- One OpenObserve organization per company, with an ingest service account that can write only there.
- Vector as the collector, in `docker-compose.prod.yml` under the Compose profile `monitoring`, configured only from `.env`.
- Off unless `TEAMUP_MONITOR_URL` is set: a deploy without it starts nothing new and changes nothing.
- Alerts go to a TeamUp channel through a Feeds webhook (in the operator's own TeamUp) and by email.
- Retention: 90 days of logs, a year of metrics.
- Metrics-only mode and redaction of emails and IP addresses, per company, for customer consent.

## What this change delivers

- The collector: container logs (JSON parsed, nginx lines split, tagged company, host and service), app and LiveKit metrics, host metrics, a status check through the public address, disk buffers, memory and CPU limits, a read-only Docker socket proxy.
- deploy.sh: starts the profile when the settings are there, removes the collector when they are gone.
- App metrics: build info, people connected, calls in progress and their people, last backup (run, success, size), slow database statements (500 ms) with a log line, every statement's time, the connection pool.
- The monitoring server: compose with pinned images, setup script, S3 bucket and role script, IAM policy, env example.
- Five dashboards (made by `monitoring/dashboards/make.py`) and ten alerts, imported per company by `monitoring/new-company.sh`.
- Tests: collector unit tests in the pinned image, deploy tests, Go tests for the new metrics.
- docs/MONITORING.md.

## What is left for switch-on day

See issues/: the VM and bucket, the first company, and the customer consent.
