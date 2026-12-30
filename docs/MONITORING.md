# Monitoring

TeamUp can send its logs, its metrics and its health to one monitoring server that you run, so you see every company's TeamUp in one place and hear about trouble before the company does.
It is off until you switch it on.
With it off, a deploy starts nothing new and changes nothing.

## What it is

There are two parts.

- **The monitoring server**: one small VM running [OpenObserve](https://openobserve.ai) (the free, self-hosted edition), behind nginx with a Let's Encrypt certificate.
  It keeps its data in an S3 bucket, so the VM's disk holds only a cache.
  Each company gets an organization of its own, with its own ingest account, dashboards and alerts.
  The files are in `monitoring/server/`.
- **The collector**: on each company's TeamUp server, a small [Vector](https://vector.dev) container that sends to the monitoring server.
  It is the `monitor` service in `docker-compose.prod.yml`, under the Compose profile `monitoring`, and it is configured only by lines in that server's `.env`.
  Its configuration is in `monitoring/collector/`.

What the collector sends, every 30 seconds:

- The app's metrics: requests, response times, errors, people online, live connections, calls in progress and the people in them, database statements and slow ones, the database connection pool, the last backup, the app's version.
- LiveKit's metrics: rooms, participants, packets, call quality.
- The machine's metrics: CPU, memory, load, disk, network.
- The status page as a visitor sees it: `https://<domain>/api/status` is fetched through the public address, and each part (app, database, Redis, file storage, LiveKit) becomes a gauge, 1 up and 0 down.
- Every container's log lines, unless the company is in metrics-only mode.
  The app's JSON lines keep their fields (request id, user id, path, status), nginx's access lines are split into fields, and every line gets `company`, `host` and `service`.

It runs read-only, with no Linux capabilities, at most half a CPU and 256 MB (it used about 36 MB in the test).
It reads Docker through a proxy that allows only listing containers and reading their logs.
When the monitoring server cannot be reached it keeps up to 256 MB per stream on disk and sends it when the server is back; past that it drops the newest, so the TeamUp server never fills up or slows down.

Why Vector and not the OpenTelemetry Collector or Fluent Bit: one small binary that reads Docker logs, scrapes Prometheus metrics, measures the host and runs the status check, with a real language (VRL) for parsing and redaction, disk buffers, and images for both Arm and x86.
The OpenTelemetry Collector needs its larger contrib build for the same, and Fluent Bit has no host metrics or remote-write as complete.

## The dashboards

`monitoring/new-company.sh` imports five, in the company's organization:

- **Overview**: people online, requests per second, errors (5xx), how long the slowest 5% of requests take, the status page as a visitor sees it, the slowest routes and the ones that fail.
- **Calls**: calls in progress and the people in them, live connections, LiveKit's rooms, participants, packets, forwarding delay and call quality.
- **Database**: statements per second by kind, statement time, slow statements (500 ms or more) and errors, the connection pool and waits for a connection, and the slow statements themselves from the logs.
- **Server**: CPU (and CPU stolen by the cloud), memory, disk, the disk forecast three days ahead, load, network, the app's memory, restarts, and what the collector is holding while the monitoring server is away.
- **Logs**: errors and lines per service, the latest errors, the most frequent ones, and a search by request id, person (user id) or any text.

Response times leave out `/ws`, the WebSocket that stays open as long as somebody has TeamUp open.
The dashboards are made by `monitoring/dashboards/make.py`; change that and run it again, then `new-company.sh` for each company.

## The alerts

Each is checked every minute.

| Alert | Fires when |
| --- | --- |
| `teamup-site-down` | the status page has not answered, as a visitor would see it, for 2 minutes |
| `teamup-component-down` | the database, Redis, file storage, LiveKit or the app has reported down for 2 minutes |
| `teamup-errors` | more than 1% of requests ended in a 5xx over 5 minutes (with some traffic) |
| `teamup-slow` | the slowest 5% of requests took over a second, over 10 minutes |
| `teamup-disk-full` | the disk is over 80% used |
| `teamup-disk-filling` | at the pace of the last 6 hours the disk is full within 3 days (and over half used) |
| `teamup-memory` | memory has been over 90% used for 5 minutes |
| `teamup-restarting` | the app or LiveKit started twice or more in 15 minutes (a deploy restarts each once) |
| `teamup-backup-missed` | the last backup that finished without a problem is over 26 hours old, or there never was one |
| `teamup-silent` | nothing has arrived from a server for 10 minutes (a server silent for over a week is taken as gone) |

An alert that fires posts a card to a TeamUp channel through a feed (it rings like a failed deploy), sends an email, or both, and posts again when it is back to normal.
Each server (and each part, for `teamup-component-down`) is its own alert, so a second one going wrong is still heard.
It does not repeat for 30 minutes (6 hours for disk and backups).
Send the feed to a TeamUp other than the one being watched, such as your own: a TeamUp that is down cannot post its own alert, so email is the other half.
The status check runs on the TeamUp server itself, so a server that is down altogether is caught by `teamup-silent` instead.

## Sizing and cost

Measured on a test company: the collector sends about 150 metric series, and a company of about 70 people writes about 30 to 40 MB of log lines a day, which OpenObserve keeps in about 150 MB a month in S3.

| Companies | Monitoring VM | About, per month |
| --- | --- | --- |
| 1 or 2 | t4g.small (2 GB, Arm) or Lightsail 2 GB | $12 to $15 |
| 3 or more | t4g.medium (4 GB, Arm) | $23 |

Add S3 at a few cents per company per month, and the TeamUp servers' outbound traffic, a few GB a month each.
On a 4 GB machine set `OO_MEMORY_LIMIT=3000M` in the monitoring server's `.env`.
Each company's TeamUp server pays for the collector with about 40 MB of memory and a little CPU.

## Retention

Logs are kept 90 days and metrics a year (`OO_RETENTION=90,metrics:365`).
OpenObserve deletes what is older itself; the bucket also has a 400-day expiry as a backstop.

## Customer consent

Logs hold names of people, email addresses, IP addresses, the paths people open and the errors they meet; metrics hold none of that.
Before switching a company on, put it in their maintenance contract: what is sent (the list in "What it is"), where it is kept (your monitoring server and its S3 bucket, and in which region), for how long (the retention above), who can see it (you), and that they can ask for metrics only, or for emails and IP addresses taken out, at any time.
Without that agreement, use metrics-only mode, which sends no log lines at all.

## Day one: switching it on

You need: an AWS account (or any machine with Docker and an S3-compatible bucket), a DNS name for the monitoring server such as `monitor.example.com`, and, for email alerts, an SMTP relay such as Amazon SES.

### 1. The bucket and its role

From your laptop, with the AWS CLI signed in:

```bash
monitoring/server/s3-bucket.sh teamup-monitoring ap-south-1
```

It makes a private, encrypted bucket that refuses plain HTTP, and the role `teamup-monitoring-role` with an instance profile of the same name that may use only that bucket (`monitoring/server/s3-policy.json`).
Anywhere other than EC2, make an access key limited by that policy instead.

### 2. The VM

Start a t4g.small (or Lightsail 2 GB) with Ubuntu 24.04 and the instance profile `teamup-monitoring-role`.
Open ports 22 (from you only), 80 and 443 (from anywhere: the collectors and Let's Encrypt).
Point the DNS name's A record at it.

### 3. Set it up

Copy the folder there and run the setup script twice: once to write `.env`, then, after you edit it, to start.

```bash
scp -r monitoring/server ubuntu@monitor.example.com:monitoring
ssh ubuntu@monitor.example.com
cd monitoring && ./setup.sh          # installs Docker, writes .env with a strong password, stops
nano .env                            # OO_DOMAIN, OO_CERT_EMAIL, OO_ROOT_EMAIL, the bucket, SMTP
./setup.sh                           # gets the certificate, starts, checks https://OO_DOMAIN/healthz
grep OO_ROOT_PASSWORD .env           # the administrator password: keep it in your password manager
```

Open `https://monitor.example.com` and sign in with `OO_ROOT_EMAIL` and that password.

### 4. A feed for the alerts

In your own TeamUp (not the company's: a TeamUp that is down cannot post its own alert), in the channel that should hear about trouble, open the channel settings, Feeds, New feed, and keep "Anyone with the address".
One feed can take every company's alerts; each card names the company.
Copy its address (`https://.../api/hooks/...`).

### 5. Add the company

From your laptop:

```bash
OO_URL=https://monitor.example.com OO_ROOT_EMAIL=ops@example.com \
  monitoring/new-company.sh acme --feed-url 'https://teamup.acme.com/api/hooks/...' --email ops@example.com
```

It asks for the administrator password, makes the organization `acme`, an ingest account that can write only there, the destinations, the dashboards and the alerts, and prints the lines for that company's TeamUp server.
The ingest token is shown once; run it again with `--rotate-token` to make a new one.
OpenObserve mails only its own users, so each `--email` address is added to the organization (it cannot sign in until you give it a password).

### 6. Switch the collector on

Add the printed lines to the `.env` of the company's TeamUp server:

```bash
TEAMUP_MONITOR_URL=https://monitor.example.com
TEAMUP_MONITOR_ORG=<printed>
TEAMUP_MONITOR_USER=collector-acme@teamup.monitoring
TEAMUP_MONITOR_TOKEN=<printed once>
TEAMUP_MONITOR_COMPANY=acme
```

Then deploy as usual (`make deploy`): it sees `TEAMUP_MONITOR_URL` and starts the collector beside TeamUp.
Within a minute the company's dashboards fill in.
A server that is not deployed with `make deploy` starts it with `docker compose --profile monitoring up -d`.

### 7. Check the alerts

`teamup-backup-missed` fires on a new server that has never had a backup, which is a good first test that the feed and email work.
Otherwise stop the app for three minutes in a quiet hour (`docker compose stop teamup`, then `start`): `teamup-site-down` fires, and recovers when it is back.

## Adding a company

Steps 4 to 6 again, with that company's name.
Nothing on the monitoring server needs restarting.

## Metrics-only mode, and redaction

For a company whose logs must not leave its server, add `--logs off` when running `new-company.sh`, or put this in its server's `.env`:

```bash
TEAMUP_MONITOR_LOGS=off
```

The collector then reads no container logs at all; the metrics, the health check and every alert except the Logs dashboard keep working.
To send logs with every email address and IP address replaced by `[redacted]` before they leave the server:

```bash
TEAMUP_MONITOR_REDACT=on
```

## Switching it off

Remove the `TEAMUP_MONITOR_*` lines from the company's `.env` and deploy: the collector and its Docker proxy are removed, and the app's metrics go back to answering only inside its container.
Its data stays on the monitoring server until retention removes it, or delete the organization there.

## Every setting

On a TeamUp server (`.env`):

| Setting | Meaning |
| --- | --- |
| `TEAMUP_MONITOR_URL` | the monitoring server; set, monitoring is on |
| `TEAMUP_MONITOR_ORG`, `_USER`, `_TOKEN` | the company's organization and ingest account |
| `TEAMUP_MONITOR_COMPANY` | the `company` tag on everything sent |
| `TEAMUP_MONITOR_HOST` | the `host` tag; `TEAMUP_DOMAIN` when not set |
| `TEAMUP_MONITOR_LOGS` | `on` (default) or `off`, metrics only |
| `TEAMUP_MONITOR_REDACT` | `on` takes emails and IP addresses out of log lines |
| `TEAMUP_MONITOR_STATUS_URL` | the page the health check opens; `https://TEAMUP_DOMAIN/api/status` when not set |
| `TEAMUP_MONITOR_TLS_VERIFY` | `false` only for a trial monitoring server with a self-signed certificate |

On the monitoring server, `monitoring/server/.env.example` explains each.

## How it was tested

`monitoring/test/collector-tests.sh` checks the collector's configuration and runs its unit tests (`monitoring/collector/tests.yaml`: parsing, tags, redaction, the health gauges) in the pinned Vector image.
`scripts/deploy_monitoring_test.go` checks that a deploy without the settings starts nothing new, that the settings add the profile, and that removing them removes the collector.
The whole kit was run on a test machine with a production-shaped TeamUp and an OpenObserve with MinIO and a mail catcher: data arrived under the right organization and tags, metrics-only mode sent no lines, redaction removed emails and addresses, the dashboards showed data, each alert fired on a forced fault and reached the TeamUp channel and the mailbox, and the collector caught up after the monitoring server had been stopped.
