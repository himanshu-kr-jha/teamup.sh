# Deploying TeamUp

## Recommendation

Run TeamUp on one VM you control, with Docker Compose.
For a company of up to 50 people, use **4 vCPU, 8 GB of memory and 100 GB of SSD**.
One VM with a nightly backup is simple to operate and has far more capacity than 50 people use outside of calls.

The sizing comes from two different kinds of evidence.

- **Everything except calls was measured.**
  It would fit in 2 vCPU and 4 GB.
  See [What was measured](#what-was-measured).
- **Calls are an estimate.**
  They are the reason for the extra headroom.
  See [Calls: an estimate](#calls-an-estimate).

If nobody will use calls, 2 vCPU and 4 GB is enough.
Disk depends on how many files people upload, because attachments dominate storage.
2000 tasks took 13 MB of database, so you can grow the disk when you need it rather than guess now.

The other options are compared under [Alternatives](#alternatives).

## The quick path: one script

`scripts/new-server.sh` does the walkthrough below, steps 3 to 10, from your own machine in one go.
Do steps 1 and 2 (DNS and the firewall) first, then run:

```bash
scripts/new-server.sh --host ubuntu@203.0.113.10 --key ~/keys/acme.pem --domain teamup.example.com
```

It asks for the organization's name and the owner's name, email and password, the password hidden.
It installs `main` as it is on GitHub, writes `.env` with new random secrets, gets the certificate, and creates the organization from inside the server before the website is switched on, so nobody can reach the setup page first.
It refuses a server that already has TeamUp.
To keep files in an S3 bucket instead of on the server, add `--files-bucket <name> --files-region <region>`; see [Files in an outside bucket](#files-in-an-outside-bucket).
At the end it keeps a copy of the server's `.env` in `~/.teamup-servers/` and writes `.deploy.<name>.env`, so `make deploy ARGS="--env .deploy.<name>.env"` updates that server.
A complete run on a fresh VM has not been verified yet; the organization step is the same one `scripts/create-org.sh` runs, which has.

`scripts/create-org.sh` is that organization step on its own, for a server that is installed but not set up: for example after its data volumes were deleted for a fresh start.
It reads the server from `.deploy.env` (or `--env FILE`), refuses a server that is already set up, and keeps the website off until the organization exists.
Before it, `make deploy` on a server with an empty database needs Postgres running for its backup step: `docker compose up -d --wait postgres redis minio` on the server.

## Walkthrough: from a fresh Ubuntu VM to a working team

This assumes Ubuntu 24.04 and a domain you control.
`teamup.example.com` stands for your own name throughout.
The secrets, start, backup, restore and upgrade commands were extracted from this file and run as written, from an empty state, against this repository's `docker-compose.prod.yml` and `nginx.conf`.
[What has not been verified](#what-has-not-been-verified) lists the parts that could not be tested on a local machine.

### 1. Point DNS at the VM

Create an A record for `teamup.example.com` pointing at the VM's public address.
Wait until it resolves, because the certificate step needs it.

```bash
dig +short teamup.example.com
```

Do not create an AAAA record unless you have checked [the IPv6 note](#security-checklist) first.

### 2. Open the firewall

Open these in your cloud provider's firewall, or security group.

| Port | Protocol | Why |
| --- | --- | --- |
| 22 | TCP | ssh, ideally from your own address only |
| 80 | TCP | certificate issue and renewal, and the redirect to HTTPS |
| 443 | TCP | the app, its WebSocket, file transfers and call signalling |
| 7881 | TCP | call media when a network blocks UDP |
| 7882 | UDP | call media |

Port 7882 UDP is what makes calls work.
Without it a call connects and then nobody can hear anybody.

LiveKit usually asks for a UDP range such as 50000-60000, and this stack deliberately does not.
Docker starts a separate `docker-proxy` process for every published port.
A test of that range had started only 2575 of the 10001 proxies after 5 minutes, used about 2 MB each, and took a 15 GB machine close to running out of memory.
All call media shares UDP 7882 instead.

Then use `ufw` for what Docker does not publish.

```bash
sudo ufw allow 22/tcp
sudo ufw allow 80/tcp
sudo ufw allow 443/tcp
sudo ufw --force enable
```

`ufw` does not protect ports Docker publishes, because Docker writes its own iptables rules.
That is why the compose file publishes only the ports in the table above, and why the provider's firewall matters.

### 3. Install Docker and certbot

```bash
curl -fsSL https://get.docker.com | sudo sh
sudo usermod -aG docker "$USER"
newgrp docker
sudo apt-get update && sudo apt-get install -y certbot git
```

### 4. Get the code

```bash
sudo mkdir -p /opt/teamup && sudo chown "$USER" /opt/teamup
git clone https://github.com/himanshu-kr-jha/teamup.sh.git /opt/teamup
cd /opt/teamup
```

Every later command runs in `/opt/teamup`.

### 5. Write the secrets

This generates every secret and puts all the configuration in one file.
Change the first line to your own domain.

```bash
DOMAIN=teamup.example.com
cat > .env <<EOF
COMPOSE_FILE=docker-compose.prod.yml
COMPOSE_PROJECT_NAME=teamup
TEAMUP_DOMAIN=$DOMAIN
TEAMUP_IMAGE=teamup:$(git rev-parse --short HEAD)
TEAMUP_VERSION=$(git describe --tags --always)
POSTGRES_PASSWORD=$(openssl rand -hex 24)
REDIS_PASSWORD=$(openssl rand -hex 24)
MINIO_ACCESS_KEY=$(openssl rand -hex 12)
MINIO_SECRET_KEY=$(openssl rand -hex 24)
LIVEKIT_API_KEY=API$(openssl rand -hex 8)
LIVEKIT_API_SECRET=$(openssl rand -hex 32)
AUTH_SECRET=$(openssl rand -hex 32)
EOF
chmod 600 .env
```

The first two lines mean a plain `docker compose` uses the production file and a fixed project name, so the commands below need no flags.
Compose stops with a message naming any setting that is missing.

**Copy `.env` somewhere other than this VM now.**
`AUTH_SECRET` decrypts the key TeamUp signs sessions with and the secret settings stored in the database (the mail password, the note-taker's API keys, the push private key), and a database backup is of no use without it.
The server refuses to start in production without it.

Sessions last as follows.
An access token lasts 15 minutes and is renewed in the background.
A refresh token lasts 30 days by default, set with `TEAMUP_REFRESH_TOKEN_TTL` (a Go duration such as `720h`, from `1h` to `2160h`).
Every refresh issues a new refresh token with the full lifetime, so this is an idle limit: a session used at least once in that time never ends by itself.
Presenting a refresh token twice more than 30 seconds apart ends the whole session, on the assumption it was stolen.

### 6. Get a certificate

A browser grants the camera, the microphone, service workers and push only over HTTPS, and it drops TeamUp's `Secure` session cookie without it.
So HTTPS is not optional.

The simplest working option for this stack is certbot in standalone mode, with the files copied to where nginx reads them.
It needs port 80, which is free at this point because nothing has started yet.

```bash
sudo certbot certonly --standalone -d "$DOMAIN" -m you@example.com --agree-tos -n

mkdir -p certs
sudo install -m 600 "/etc/letsencrypt/live/$DOMAIN/fullchain.pem" certs/tls.crt
sudo install -m 600 "/etc/letsencrypt/live/$DOMAIN/privkey.pem" certs/tls.key
```

Now make renewal work.
Certbot's timer renews by itself, and it runs these hooks.
nginx has to stop for a few seconds, because standalone mode needs port 80.

```bash
sudo tee /etc/letsencrypt/renewal-hooks/pre/teamup.sh <<'EOF'
#!/bin/sh
cd /opt/teamup && docker compose stop nginx
EOF
sudo tee /etc/letsencrypt/renewal-hooks/deploy/teamup.sh <<'EOF'
#!/bin/sh
install -m 600 "$RENEWED_LINEAGE/fullchain.pem" /opt/teamup/certs/tls.crt
install -m 600 "$RENEWED_LINEAGE/privkey.pem" /opt/teamup/certs/tls.key
EOF
sudo tee /etc/letsencrypt/renewal-hooks/post/teamup.sh <<'EOF'
#!/bin/sh
cd /opt/teamup && docker compose start nginx
EOF
sudo chmod +x /etc/letsencrypt/renewal-hooks/*/teamup.sh
```

After step 7, check it with `sudo certbot renew --dry-run`.

### 7. Build and start

No image is published to a registry yet, so you build one from the checkout.

```bash
docker compose build teamup
docker compose up -d
```

The build includes the web app and needs no Node or Go on the VM.
With no cache it took about 90 seconds on a 12-core machine, so expect several minutes on a smaller VM.
The web app part fits in 1 GB of memory.
The Go part was not measured on its own.

`docker compose up -d` applies database migrations first, through the short-lived `migrate` service, and then starts the server.
Check that all of it came up.

```bash
docker compose ps -a
docker compose logs migrate
```

`migrate` should show `Exited (0)` and every other service `Up`.
`teamup` reports `unhealthy` until you finish the wizard, because the wizard is what creates the storage bucket.

### 8. Run the setup wizard, straight away

Open `https://teamup.example.com`, or run `scripts/create-org.sh` from your machine instead, which fills in the keys below from the server's `.env` itself.

The wizard asks for a setup code, so that only whoever runs the server can set it up.
The server prints it to its log when it starts; read it with `sudo docker compose logs teamup | grep setup_code`.
`scripts/create-org.sh` reads it for you.
The code stops working once setup is done.

| Screen | What to enter |
| --- | --- |
| Organization | Your company's name and a subdomain |
| Admin User | Your name, your email and a password of at least 12 characters. This is the owner account. |
| Services: MinIO | Endpoint `minio:9000`, bucket `teamup-files`, and `MINIO_ACCESS_KEY` and `MINIO_SECRET_KEY` from `.env` |
| Services: LiveKit | URL `http://livekit:7880`, and `LIVEKIT_API_KEY` and `LIVEKIT_API_SECRET` from `.env` |
| Services: SMTP | Optional, and it can be set up later under **Organization**, **Email**. Without it, new members' passwords appear on screen for you to pass on. |

Use `grep -E 'MINIO|LIVEKIT' .env` to read the values.
Press both Test buttons, then **Next**, then **Create Organization**.
Then check the stack is healthy.

```bash
docker compose ps
docker compose exec -T nginx wget -qO- http://teamup:8080/readyz
```

The second command should begin `{"status":"ready"`.

### 9. Create your people and teams

Sign in with the owner account, and go to **Organization**.

1.
   On **Members**, use **Add member** for one person or **Import CSV** for everybody at once.
2.
   With a mail server set up under **Email**, each person is emailed their sign-in details.
   Without one, or if sending fails, the dialog says why and each person's temporary password is shown once, so pass it on then.
   They must change it the first time they sign in.
3.
   On **Teams**, create your teams, set each team's manager and add its members.

A team's manager is who sees that team's scrum tab and contribution view under **Tasks**.

### Sending email

New members' sign-in details are emailed through a mail server you set up under **Organization**, **Email**, as an administrator.
Fill in the server, port, username, password and the address mail comes from, press **Save**, then **Send test email**, which goes to your own address.

| Provider | Server | Port | Username and password |
| --- | --- | --- | --- |
| Gmail | `smtp.gmail.com` | 587 | Your Gmail address and an app password (Google Account, Security, App passwords; it needs two-step verification) |
| Amazon SES | `email-smtp.<region>.amazonaws.com` | 587 | SMTP credentials made in the SES console, with the from address verified there |
| Brevo | `smtp-relay.brevo.com` | 587 | The SMTP login and key from Brevo's settings |

Use port 587 or 465.
AWS blocks outbound port 25 on EC2 by default, and TeamUp never sends a password to a server across the network without encryption.
Gmail is the quickest to try, but it limits how many messages a day it sends and shows your Gmail address as the sender.
The password is stored in the database with the other organization settings, is never shown again, and is kept when you save with the field left blank.

### 10. Set up backups

Follow [Backups](#backups) now, before anybody relies on the system.

## What was measured

The production stack ran with the CPU and memory limits in `docker-compose.prod.yml`, seeded through the API with 50 users, 5 teams and 2000 tasks.
A small script then simulated 50 people through nginx over TLS.

- 48 people polled `GET /api/tasks/dashboard` every 30 seconds, each with a WebSocket open.
- One organization admin did the same, which is the widest dashboard.
- One manager ran the scrum tab about every 15 seconds: the team dashboard, the scrum history and the contribution view, saving a scrum every 90 seconds or so.

The second run polled every 3 seconds instead, to see how much headroom there is.
There were no errors in either run and all 50 WebSockets stayed open.

| Latency in ms | 5 min, 30 s polling: p50 | p95 | max | 2.5 min, 3 s polling: p50 | p95 | max |
| --- | --- | --- | --- | --- | --- | --- |
| Person's dashboard | 14.8 | 22.8 | 72 | 8.3 | 14.9 | 2864 |
| Admin's dashboard | 38.8 | 44.9 | 45 | 30.4 | 49.2 | 49 |
| Manager's team dashboard | 15.3 | 18.4 | 18 | 13.8 | 20.8 | 21 |
| Scrum history | 5.8 | 9.6 | 10 | 7.1 | 10.6 | 11 |
| Contribution view | 12.4 | 20.7 | 21 | 11.1 | 13.4 | 13 |
| Saving a scrum | 32.4 | 35.6 | 36 | 32.9 | 32.9 | 33 |

The 2864 ms maximum came while all 50 people were signing in at once.
Sign-in deliberately costs CPU to verify a password, and the app is limited to one CPU, so a simultaneous rush queues for a few seconds.

| Container, 30 s polling | CPU, % of one core: avg | max | Memory: avg MiB | max MiB | 3 s polling: CPU avg | CPU max | Memory max MiB |
| --- | --- | --- | --- | --- | --- | --- | --- |
| teamup | 4.8 | 100.8 | 31 | 32 | 11.7 | 100.8 | 33 |
| postgres | 1.4 | 6.4 | 125 | 127 | 4.6 | 10.7 | 128 |
| redis | 1.7 | 6.1 | 11 | 13 | 1.6 | 5.9 | 12 |
| nginx | 1.0 | 3.4 | 16 | 17 | 1.7 | 2.3 | 17 |
| minio | 0.1 | 1.7 | 64 | 65 | 0.1 | 0.2 | 64 |
| livekit, no calls | 0.5 | 4.8 | 49 | 50 | 0.5 | 4.4 | 50 |

The 100.8% peak for `teamup` is the sign-in rush too.
Postgres held 26 connections throughout, which is the app's fixed pool of 25 plus the measuring session, against a limit of 100.
The six containers together used about 300 MiB and well under one core.

Read these numbers with their limits in mind.

- The test ran on a shared 12-core laptop over loopback, so there was no real network, and the VM's CPU may be slower.
- It models dashboards and open sockets.
  A real browser makes more varied requests, and no chat traffic or file transfer was simulated.
- 2000 tasks is a modest history.
  Latency will rise with data, though these numbers leave a lot of room.

So this shows that 50 people are far from the limit of a small VM, and it is not a capacity figure beyond that.

### Calls: an estimate

Nothing here measured a real call with many people, and these numbers cannot be measured with a script.
They are estimates, with the reasoning shown so you can redo them for your own meetings.

LiveKit forwards video without re-encoding it.
So the server's outgoing bandwidth is roughly the sum, over everybody watching, of what they watch.
The one data point available is a two-person test call with a fake camera, where the publisher sent about 1.3 Mbit/s and the other person received about 0.8 Mbit/s.

| Meeting | Into the server | Out of the server | Reasoning |
| --- | --- | --- | --- |
| 5 people, cameras on | 8 Mbit/s | 15 Mbit/s | 5 × 1.5 up, and 5 people each watching 4 tiles at about 0.75 |
| 10 people, cameras on | 15 Mbit/s | 40 Mbit/s | 10 × 1.5 up, and 10 people each watching 9 small tiles at about 0.4 |
| All-hands: 1 presenter, 49 watching | 2 Mbit/s | 75 Mbit/s | 49 × about 1.5 |

Allow about 4 GB per hour for each 10 Mbit/s going out, and check what your provider charges for it.
For CPU, assume one vCPU per 100 to 200 Mbit/s forwarded, which is a rule of thumb rather than something tested here.
Compose limits LiveKit to 2 CPUs and 4 GB, which is what those meetings need at that rule of thumb, and it is why the recommendation is 4 vCPU rather than 2.
Run a real all-hands as a test before relying on it, and watch `docker stats`.

## Backups

Two things hold durable data: Postgres and the MinIO volume.
Redis holds presence and wizard sessions only, so it needs no backup.

The backup is `scripts/backup-db.sh`, which every deploy keeps up to date on the server.
`scripts/new-server.sh` sets it up, run by cron at 23:55 in the server's time zone (`--timezone Asia/Kolkata` sets that).
It keeps 14 days in `backups/` on the server: the database, the `.env`, and the MinIO files when they live on the server.
Copying the MinIO files stops MinIO for a moment so the copy is consistent, so uploads fail during that moment.

On a server set up by hand, point `backup.sh` at it once and schedule it:

```bash
printf '#!/bin/sh\nexec /opt/teamup/scripts/backup-db.sh "$@"\n' | sudo tee /opt/teamup/backup.sh >/dev/null
sudo chmod +x /opt/teamup/backup.sh
(sudo crontab -l 2>/dev/null; echo '55 23 * * * /opt/teamup/backup.sh >> /opt/teamup/backups/backup.log 2>&1') | sudo crontab -
```

A backup on the same disk does not survive losing the VM, so copy `backups/` off it, or keep the files in an outside bucket.

### In the files bucket, one object with every night's copy behind it

When the files live in an outside bucket, the database also goes there each night as one object, `_backups/teamup-db.dump`, written over every time.
Turn on versioning for the bucket: it then keeps each night's copy behind the latest, so the bucket shows one file however many nights there are.
How long the old copies stay is the bucket's lifecycle rule; "Permanently delete noncurrent versions" after 30 days keeps the last 30 nights.
A deploy backs up first, so a deploy day has one more copy.

The bucket's key needs `s3:ListBucketVersions` and `s3:GetObjectVersion` as well as reading and writing; the policy in "Files in an outside bucket" (`s3:*` on the bucket alone) has them.

From your machine, with the server named in `.deploy.env` (or `--env FILE`):

```bash
scripts/db-backups.sh list                    # every copy, newest first, with its size and version
scripts/db-backups.sh get                     # the latest, saved here as teamup-db-<date>.dump
scripts/db-backups.sh get --days-ago 7        # the last one made 7 days ago
scripts/db-backups.sh get --date 2026-11-14   # the last one made that day
scripts/db-backups.sh get --version <id>      # exactly that copy
```

The key stays on the server: it asks the bucket, and the copy comes back over ssh.
Restore it as below, with the server's `.env` from `~/.teamup-servers/`.

The backups hold every message and the secrets in `.env`, so encrypt them wherever they go.

### Restore

This was tested by destroying every volume with `docker compose down -v` and restoring.
All 2003 tasks, 51 users and 9 saved scrums came back, the owner signed in, and a file uploaded before the backup downloaded with the same contents.

The `.env` has to be the one from the same deployment, because of `AUTH_SECRET`.

```bash
D=2026-11-06    # the date of the backup
docker compose down -v
docker compose up -d --wait postgres
docker compose exec -T postgres pg_restore -U teamup -d teamup --no-owner < "backups/postgres-$D.dump"
docker compose create minio
docker run --rm -v teamup_minio-data:/data -v "$PWD/backups":/backup:ro alpine:3.20 \
  tar xzpf "/backup/minio-$D.tar.gz" -C /data
docker compose up -d
```

`down -v` deletes the data, so check that the backup files exist before you run it.
Plain `docker compose down` keeps all data, which was tested as well.
Do not skip `--wait`: on an empty volume Postgres restarts once during its first start, and a restore that begins too early fails to connect.

Test a restore on another machine now and then.
A backup you have never restored is only a hope.

## Upgrades and rollback

### Upgrading

From your own machine, `make deploy` does all of this for you, and keeps going if your connection drops.
[BUILD-AND-DEPLOY.md](BUILD-AND-DEPLOY.md) describes it; the steps below are what it runs, for doing it by hand.

Back up, build the new version under a new tag, and start it.
Keep the old image, because it is what makes rollback possible.

```bash
cd /opt/teamup
./backup.sh
git fetch && git checkout <the version you want>
sed -i "s/^TEAMUP_IMAGE=.*/TEAMUP_IMAGE=teamup:$(git rev-parse --short HEAD)/" .env
docker compose build teamup
docker compose up -d
docker compose restart nginx
docker compose logs migrate
docker compose ps
```

`migrate` runs first and the new server starts only if it succeeds.
The log should end `version <old> -> <new>`, and `migrate` should show `Exited (0)`.
nginx follows the new container by itself, and it is restarted here only to pick up any change to `nginx.conf`.

If `/opt/teamup` was copied onto the VM rather than cloned, there is no `git` step.
Copy the new tree over it instead, and do not overwrite `.env`, `certs/` or `backups/`.

To update Postgres, Redis, nginx, MinIO or LiveKit, change the pinned version in `docker-compose.prod.yml` and run `docker compose up -d`.
Minor versions of Postgres are safe this way.
A new major version of Postgres is not, because its data format changes: dump and restore instead.

Do not run `docker image prune -a`, because it deletes the previous version you would roll back to.

### What people with TeamUp open see

Upgrading the server briefly disconnects everybody's socket, and it reconnects by itself.
The web app itself changes only when somebody chooses to.
A new version never reloads an open tab, because a reload would drop whoever is in a call there.
Instead the page offers **A new version of TeamUp is available** with a **Reload** button, once nobody is in a call in that tab.
Pressing it in one tab leaves other tabs alone, so a call in another tab carries on.
A tab left open looks for a new version once an hour.

An upgrade does end calls in progress if it changes LiveKit's container, because the room is on that container.
A change to `LIVEKIT_CONFIG` in the compose file does that, so tell people first.

### Upgrading to migration 0024 from migration 0016

This upgrade adds eight migrations.

| Migration | What it does to existing data |
| --- | --- |
| `0017_call_attendance` | New tables for who joined and left a call. No existing row changes. |
| `0018_call_knock_requests` | New table. No existing row changes. |
| `0019_standing_meetings` | New table and new columns on `calls`. No existing row changes. |
| `0020_calendar` | New table and a new column on `calls`. No existing row changes. |
| `0021_scrum_added_to` | New columns on the scrum tables. Saved scrums read as they did. |
| `0022_close_stale_calls` | Ends every unscheduled call still marked active a day after it started, as of the last time anybody was seen in it. |
| `0023_task_watchers_added_by` | Records who added each watcher. An old row counts as added by somebody else only if a `task.added` notification exists for it, and otherwise counts as the person following the task themselves, so it stops counting towards **Added to**. |
| `0024_standing_meeting_schedules` | New table, filled from any standing meetings. |

It also changes the compose file, because LiveKit gets its webhook, so LiveKit's container is recreated and calls in progress end.
It is the first upgrade away from the old way of updating the web app, so tabs opened before it behave differently once.
They do not reload, which is the point, but they also have no offer to show, and reloading one tab keeps the old version while its service worker waits.
People get the new version by closing every TeamUp tab and opening it again.
Until they do they run the old web app against the new server, and the rehearsal below saw such a tab stay open and reload but did not try its features.

**Rehearsal.**
The steps above were run on one machine against a copy of the 2026-11-06 backup of the live pilot, with a browser held open throughout.

| Check | Result |
| --- | --- |
| Migrations | `version 16 -> 24`, not dirty |
| Existing rows | 36 of 37 tables identical row for row on the columns they had before; `schema_migrations` differs because it holds the version |
| `./backup.sh` equivalent | 1.6 seconds |
| `docker compose up -d` | 11.9 seconds, most of it waiting for LiveKit to report healthy |
| Site unavailable to a client polling every 200 ms | 16.3 seconds, including the nginx restart |
| Sign-in, tasks, chat, calls, calendar and settings in a real browser | All load, with no page errors |
| A tab left open through the upgrade | Not reloaded |
| A real call through nginx | Signed `room_started`, `participant_joined`, `participant_left` and `room_finished` all answered 200, and one session was recorded |

The backup is small: 2 people, 1 task, 2 messages and 1 call, and the time will grow with real data.
Building the image is not in those times, and takes several minutes on a small VM.
`0022` closed 0 calls and `0023` had 0 watcher rows to classify, because the pilot had no stale calls and no watchers.
Both were therefore also checked with rows planted on a copy of the backup.
A call 5 days old whose only person left after an hour ended with a duration of 60 minutes.
A call 3 days old whose person was last seen joining 10 minutes in ended with a duration of 10 minutes.
A call 2 hours old stayed active.
A watcher with a `task.added` notification counted as added by somebody else, and one without counted as self-added.

The rehearsal could not use the live image, because it was built from an uncommitted tree that no longer exists.
An image of commit `9b339c9` stood in for it, with the files for migrations 15 and 16 added.
The stand-in has no scrum features, it was checked only for sign-in, pages and basic writes, and the live image was never run.
It also ran with throwaway secrets, so `signing_keys` was replaced and the owner's password set on the copy, and with `node_ip: 127.0.0.1` so that a call could connect on one machine.

### Upgrading past migration 0024

| Migration | What it does to existing data |
| --- | --- |
| `0025_forwarded_messages_and_avatars` | Adds `messages.forwarded`, false for every existing message, and a new `user_avatars` table. Its down migration drops both and sets uploaded pictures back to initials. |
| `0069_storage_quotas` | Adds the storage settings and per-person quota tables, the "removed by the sender" columns on `attachments` and `call_message_files`, and gives `storage.manage` to the built-in admin role. It deletes nothing: somebody already over 5 GB is simply full, with every file kept. Its down migration drops the tables and columns and takes `storage.manage` back. |
| `0070_drive_items` | Adds Drive's `drive_items` (every file and folder in Drive) and `drive_uploads` (uploads asked for and not yet finished) tables. Existing files in chat, tasks and meetings are not moved or copied into Drive. Its down migration drops both tables, which forgets every Drive file and folder while their bytes stay in the bucket under `org-<org>/drive/`. |
| `0071_drive_grants` | Adds Drive's `drive_grants` table: who an item is shared with, a person or a team, as a viewer or an editor. Nothing is shared when it runs. Its down migration drops the table, which unshares everything shared with people and teams; link access on items stays in `drive_items`. |
| `0072_drive_team_handover` | Adds `drive_items.handed_over_from_team`, the team a handed-over folder came from, empty for every existing item. Team folders themselves need no new table: each team's root is made the first time somebody on the team opens Drive. Its down migration drops the column, so folders already handed over stop saying which team they came from; they stay in their receivers' My files. |
| `0073_drive_leaver_handover` | Adds an index on `drive_items.handed_over_from`, the person a handed-over item came from. The column has been there since `0070` and is written from now on, when deactivating somebody hands their Drive to a receiver; the index makes finding what came from somebody, and clearing it if their row is ever really deleted, a lookup. It changes no data. Its down migration drops the index. |

The status page's history lives in Redis, under `teamup:status:*`, and needs no migration.

### Rolling back

A migration changes the database, and the old code does not know about the change.
If you only point `TEAMUP_IMAGE` back at the old image, the old `migrate` refuses to run, the server does not start and the site answers 502.

```
Error: migrate up: no migration found for version 24: read down for version 24 .: file does not exist
```

That failure is protecting you, and you have two ways through it.
Both were run against the rehearsal above, and each brought the old version back with sign-in, tasks, chat and calls working.

**Roll the migrations back first**, using the new image, because only it has the files to do that.
Run the middle command once for each migration the new version added, which is eight going from 0024 to 0016.
`ls migrations` in each version shows how many that is.

```bash
docker compose stop teamup
docker compose run --rm --no-deps migrate migrate down
# Put the old version's docker-compose.prod.yml and nginx.conf back, set TEAMUP_IMAGE in .env to the old tag, then:
docker compose up -d
```

Eight steps took 6 seconds.
The resulting schema was identical to the one in the backup, with no difference at all in `pg_dump --schema-only`.
Tasks, messages and calls written since the upgrade were kept.
What the rolled-back migrations own is gone for good, so read the `.down.sql` files before you run them.
From 0024 to 0016 that is calendar blocks, standing meetings, meetings not yet held and cancelled ones, the attendance log of every call, knock requests, who added each watcher, and any saved scrum rows for tasks people were added to.
Calls that `0022` closed stay closed.
Going forward again afterwards also worked, and applied `version 16 -> 24`.

**Or restore the backup you took before upgrading**, as described under [Restore](#restore), with the old version's files and image in place.
It took 26 seconds here, and every table's row count matched the moment before the upgrade.
It loses everything since the backup, so prefer it only when a migration failed or a down migration would lose something you care about more.

**Running the old server on the new schema is not a rollback.**
Starting it past `migrate` with `docker compose up -d --no-deps teamup` did work: the stand-in signed in, loaded every page and wrote tasks, messages and calls with no errors.
But that is one stand-in image and not a promise, a watcher it adds has no `added_by`, and so it would count as added by somebody else when the new version returns.
Use it only to get through an emergency while you do one of the two above.

If a migration fails partway, `docker compose logs migrate` prints what to do.
Check with `docker compose run --rm --no-deps migrate migrate version`.

### Where images come from

- **Build on the VM.**
  This is the path above, and it always matches your checkout.
- **Build elsewhere and copy it.**
  On another machine, run `docker build -t teamup:v1 .` and `docker save teamup:v1 | ssh vm docker load`, then set `TEAMUP_IMAGE=teamup:v1` in `.env`.
- **A registry.**
  `release.yml` publishes to `ghcr.io/himanshu-kr-jha/teamup.sh` when a `v*` tag is pushed.
  No tag exists yet, so no image exists yet, and pulling it currently fails with `denied`.
  Once there is one, set `TEAMUP_IMAGE` to its exact version and use `docker compose pull`.

Avoid `latest` on anything in production.
It changes under you, a rebuilt VM would run something you never tested, and rollback has nothing to name.
That is why the compose file pins all six images, and why the example above tags images by commit.

### Object storage

MinIO has archived its open-source project and no longer issues security updates for it.
It removed its images: `minio/minio` on Docker Hub now answers "pull access denied", `quay.io/minio/minio` answers 401 and `dl.min.io` answers 410 Gone.
Machines with the image already cached keep working, which hides the problem until you build a new one.

So the compose file uses `cgr.dev/chainguard/minio`, which Chainguard still builds.
It was the only working source found, and it is what all the testing here ran against, version `RELEASE.2026-10-23T20-06-51Z`.
Its free tier publishes only `latest`, so the file pins a digest.
Chainguard does not promise to keep old digests, so if a pull ever fails, take the current digest with `docker buildx imagetools inspect cgr.dev/chainguard/minio:latest`.
A VM that already holds the image is not affected, and your data lives in the volume rather than in the image.

Your risk here is limited because MinIO is not published directly and is reached only through the signed `/teamup-files/` path on nginx.
If you would rather not run it at all, keep files in an outside bucket instead, as the next section says.

### Files in an outside bucket

Files can live in an S3 bucket instead of the MinIO container: Amazon S3, or a Lightsail bucket, which is S3 underneath and sold with its traffic included.
Files then survive losing the server, the nightly backup is the database alone, and MinIO's memory stays free.

`.env` says so with these settings, which `docker-compose.prod.yml` reads in place of MinIO's:

```bash
FILES_ENDPOINT=s3.ap-south-1.amazonaws.com
FILES_REGION=ap-south-1
FILES_BUCKET=acme-teamup-files
FILES_ACCESS_KEY=...
FILES_SECRET_KEY=...
MINIO_REPLICAS=0
```

`FILES_REGION` is part of every signature, so it has to be the bucket's own region.
`MINIO_REPLICAS=0` leaves the MinIO container off; the `minio` service stays in the file so a server can switch back.
`scripts/new-server.sh --files-bucket acme-teamup-files --files-region ap-south-1` writes all of this and asks for the key, hidden as you type.

The bucket has to exist already, and stay private: the browser gets a short-lived signed address for each file, so nothing needs to be public.
Give the key access to this bucket alone.
On Lightsail that is Storage, then the bucket, then Permissions, then Create access key.

Browsers upload straight into the bucket, so the bucket has to allow the site's origin (CORS), or every upload fails with nothing on the page but a network error.
`new-server.sh` checks this before it touches the server, and sets the rule itself when the key is allowed to.
Otherwise set it yourself; with the AWS CLI:

```bash
aws s3api put-bucket-cors --bucket acme-teamup-files --cors-configuration '{"CORSRules":[{
  "AllowedOrigins":["https://teamup.example.com"],"AllowedMethods":["GET","HEAD","PUT"],
  "AllowedHeaders":["*"],"ExposeHeaders":["ETag","Content-Length","Content-Range","Accept-Ranges"],"MaxAgeSeconds":3600}]}'
```

The exposed range headers let the PDF viewer load a large PDF a piece at a time.
Check it from anywhere; the answer must name your site in `access-control-allow-origin`:

```bash
curl -si -X OPTIONS https://s3.ap-south-1.amazonaws.com/acme-teamup-files/x \
  -H 'Origin: https://teamup.example.com' -H 'Access-Control-Request-Method: PUT' | grep -i allow-origin
```

Turn on versioning for the bucket if you want a deleted file to be recoverable, since the nightly backup no longer holds files.
With no MinIO container, nginx logs that `minio` could not be resolved every few seconds; that is expected and harmless, because nothing is sent to `/teamup-files/` any more.

Moving a server that already has files from MinIO to a bucket means copying them across first, for example with `mc mirror` or `aws s3 sync` from a restored MinIO backup, keeping each object's key.

#### No key on the server: the EC2 instance's IAM role

On an EC2 server, the bucket can be reached with no key at all.
An IAM role attached to the instance (an instance profile) gives the server temporary credentials, which AWS hands out through the instance metadata service and replaces by itself every few hours.
Nothing secret is written to `.env`, so there is no key to leak, rotate or have deleted from under the server.
The app, the nightly backup and `scripts/db-backups.sh` all use the role whenever both key settings are empty.

1. Create the role: in IAM, Roles, Create role, trusted entity "AWS service", use case "EC2".
   Give it this policy and nothing else, with your bucket's name.
   It is what the app, its large uploads in parts and the nightly backups use, and no more: no bucket settings, no deleting the bucket.

   ```json
   {
     "Version": "2012-10-17",
     "Statement": [
       {
         "Effect": "Allow",
         "Action": ["s3:ListBucket", "s3:ListBucketVersions", "s3:ListBucketMultipartUploads"],
         "Resource": "arn:aws:s3:::acme-teamup-files"
       },
       {
         "Effect": "Allow",
         "Action": ["s3:GetObject", "s3:GetObjectVersion", "s3:PutObject", "s3:DeleteObject",
                    "s3:AbortMultipartUpload", "s3:ListMultipartUploadParts"],
         "Resource": "arn:aws:s3:::acme-teamup-files/*"
       }
     ]
   }
   ```

   `new-server.sh` sets the bucket's CORS rule itself only when it is allowed `s3:PutBucketCORS`; without it, it says what to set by hand.

2. Attach it: in EC2, select the instance, then Actions, Security, Modify IAM role.
3. Let containers reach the metadata service.
   The app runs in a container, one network hop further from the instance than the host, and IMDSv2 answers only as many hops as the instance allows.
   Allow two:

   ```bash
   aws ec2 modify-instance-metadata-options --instance-id i-0123456789abcdef0 \
     --http-tokens required --http-put-response-hop-limit 2
   ```

   In the console this is Actions, Instance settings, Modify instance metadata options, "Metadata response hop limit" 2.
4. Empty the key in `.env`, keeping both lines:

   ```bash
   FILES_ACCESS_KEY=
   FILES_SECRET_KEY=
   ```

   Keep the lines rather than deleting them: with no `FILES_ACCESS_KEY` line at all, `docker-compose.prod.yml` falls back to the MinIO container's key, which the bucket refuses.
5. Restart the app with `docker compose up -d teamup`, upload a file, and check the backup with `scripts/db-backups.sh list` from your machine.
6. Delete the old access key in IAM.

A new server gets this from the start with `scripts/new-server.sh --files-bucket acme-teamup-files --files-region ap-south-1 --files-role`, once the role is attached and the hop limit is 2.
The setup wizard takes it the same way: leave both storage keys empty.

Half a key, one part set and the other empty, stops the app at start-up, and the backup says so, rather than failing at the first upload.

Signed links last until the credentials they were signed with expire.
The app takes new credentials when four fifths of the old ones' lifetime has gone, so a link signed just before has at least an hour left, which covers every link TeamUp hands out (an hour at most).

Call recording with the role has not been verified.
LiveKit Egress uploads recordings with the key the app hands it, and with an empty one it is left to find credentials of its own, which has not been tested.
Keep a key on a server that records; recording is off unless `TEAMUP_RECORDING_ENABLED` is set.

## Monitoring

Logs, metrics, health and alerts for every company's server, sent to one self-hosted OpenObserve, are ready to switch on and off by default.
[MONITORING.md](MONITORING.md) has the day-one steps.

## Security checklist

Each item here is true of this code, and most were checked against the running stack.

- [ ] **Complete the wizard soon after the stack is up.**
      It needs the setup code from the server's log, so nobody else can, but there is no reason to leave it open.
- [ ] **Keep `/metrics` private.**
      It has no authentication, so the app does not serve it on its main port at all.
      It is served on its own address, `TEAMUP_METRICS_ADDR`, which is `127.0.0.1:9091` inside the container and so reachable by nobody.
      The shipped `nginx.conf` also answers 404 for `/metrics` and for the readiness endpoints, which name internal hosts and the version, and the app's own port is not published.
      To scrape it, run Prometheus on the compose network, set `TEAMUP_METRICS_ADDR=0.0.0.0:9091` for the `teamup` service, and use `http://teamup:9091/metrics`.
      The monitoring kit ([MONITORING.md](MONITORING.md)) does exactly that when `TEAMUP_MONITOR_URL` is set, with no port published.
- [ ] **Use password sign-in.**
      Sign-in through Google, Microsoft or a custom provider was removed until single sign-on is rebuilt, so there is nothing to configure and the login page offers passwords only.
- [ ] **Know how login is rate limited.**
      The app limits repeated wrong passwords itself and answers `429`, and `nginx.conf` adds a limit per address on top: a burst of 50 attempts, then one every 6 seconds.
      The login page shows those as "Login failed".
      If you put anything else in front of the app, keep the limit in the app and add your own in front.
- [ ] **Check the address nginx sees.**
      The limit is per client address.
      Run `docker compose logs nginx | tail` after signing in, and confirm it shows real client addresses.
      If every line shows a `172.x` Docker address, everyone shares one limit.
      That is what happens when a connection goes through Docker's userland proxy, which it does for IPv6 unless Docker's IPv6 support is set up, so leave the AAAA record out unless you have checked this.
- [ ] **Publish only what is listed in step 2.**
      Check with `docker compose ps`.
      Postgres, Redis, MinIO and the app must show no host port.
- [ ] **Protect `.env` and the backups.**
      `AUTH_SECRET` decrypts the signing key.
      With the wrong one the server refuses to start and says so, and without the original you have to delete the key from the database, which signs everybody out.
- [ ] **Never set `TEAMUP_INSECURE_COOKIES` here.**
      The server refuses to start with it in production.
- [ ] **Keep the OS patched,** for example with `unattended-upgrades`, and review the pinned image versions every few months.

**Resetting a forgotten password.**
There is no email reset, because email is optional here, so the login page tells people to ask an administrator.
An owner or admin opens the Organization page, finds the member and chooses **Reset password**.
The temporary password is shown once, the member is signed out everywhere, and they have to choose a new password at their next sign-in.
An admin cannot reset an owner, and nobody can reset their own password this way.
If the only owner forgets theirs, a second owner is the way back in, so make one.
A deleted member can be added back with the same email, and they come back as a new account.

## Alternatives

| | Single VM, Compose (recommended) | Managed DB and storage, plus a VM | Kubernetes, Helm chart | Single binary and systemd |
| --- | --- | --- | --- | --- |
| **Status here** | Run end to end for this guide | The app supports it, but this exact setup is untested | **Beta.** Templates render and validate, but it has never been installed on a live cluster | The binary is real and `release.yml` builds it, but this setup is untested |
| **You operate** | One VM, six containers | One VM with app, nginx and LiveKit, plus provider services | A cluster, plus Postgres, Redis, S3 and LiveKit, none of which the chart bundles | One VM, and installing and upgrading every service by hand |
| **Backups** | Your script, your job | The provider's point-in-time recovery | Depends on the services you choose | Your job |
| **Survives losing the machine** | No: restore from backup, likely about an hour | Data yes, app after a re-deploy | Yes for the app, if you set it up that way | No |
| **Upgrade downtime** | A few seconds | A few seconds | Potentially none, with rolling updates across replicas | A few seconds |
| **Extra monthly cost, beyond the VM** | None | Managed Postgres and object storage | Control plane, nodes, and more of your time | None |
| **LiveKit** | Works: one UDP port | Same as Compose, on the VM | Needs cluster-specific UDP and external address setup that no chart default gets right | LiveKit's own install, with host networking and no port problem |
| **Choose it when** | You are starting out, up to about 50 to 100 people | You want someone else responsible for the data, or cannot accept losing up to a day of it | You already run Kubernetes and have people who know it | You cannot use Docker |

### When to move off the single VM

Do not move off for performance alone unless a measurement tells you to.
The measured load here is a small fraction of the VM.
These are the signals worth acting on.

- **You cannot accept losing a day of data.**
  Move Postgres to a managed service with point-in-time recovery.
  This is the most likely first step, and it needs only `TEAMUP_DATABASE_URL` changing, in both places it appears in the compose file.
- **Attachments outgrow the disk.**
  Move files to S3 or R2 before you resize the disk again, since a large MinIO volume also makes the nightly backup slow.
- **Calls hurt everything else.**
  If large calls push the VM's CPU over about 70%, or your bandwidth bill grows, move LiveKit to a VM of its own or to LiveKit Cloud.
  Set `TEAMUP_LIVEKIT_URL` and update the `/livekit/` location in `nginx.conf`.
- **Downtime during a deploy or a VM failure is no longer acceptable.**
  Several replicas of the app share state over Redis, and this is when the Helm chart becomes worth its cost.
  Expect to spend real time on it, because nobody has installed it on a live cluster yet.

## Reference

### Why files go through nginx

Uploads and inline images do not pass through the app.
The server signs a URL and the browser opens it directly, at `https://<your domain>/teamup-files/<object key>`.
A test from a real browser uploaded a 1 MiB file with one PUT and a 20 MiB file in parts, both through nginx, and downloaded the first back.
Three things about the `location /teamup-files/` block in `nginx.conf` matter, because an S3 signature covers the path, the query string and the `Host` header.

- **The location prefix is the bucket name.**
  Rename the bucket and you must rename the location.
- **Nothing may rewrite the path.**
- **`proxy_set_header Host $http_host;` must stay.**
  Anything else produces `SignatureDoesNotMatch` on every upload.

`TEAMUP_MINIO_ENDPOINT` is the address the browser uses, and it is set from `TEAMUP_DOMAIN`.
`TEAMUP_MINIO_INTERNAL_ENDPOINT` is what the server itself dials, on the compose network.
`TEAMUP_MINIO_REGION` is part of the signing key, so leave it at `us-east-1` unless you also set `MINIO_REGION` on the minio service.
With files in an outside bucket none of this applies: the browser and the server both use the bucket's own address.

### Upload limits

`TEAMUP_MAX_UPLOAD_BYTES` (5 GiB here) is the largest file accepted, and it is signed into every URL, so storage rejects anything else.
`TEAMUP_MULTIPART_THRESHOLD_BYTES` (16 MiB here) is where a file stops going up in one PUT and starts going up in resumable parts.
Above the threshold no request carries more than one part, so raising the maximum does not mean touching nginx.
`client_max_body_size` on `/teamup-files/` must stay above the threshold.

An interrupted multipart upload holds its parts in storage without appearing as an object.
An hourly sweep aborts ones that nobody has come back to for 24 hours, and no bucket lifecycle rule is needed.

### Storage quotas

Every person may store 5 GB by default, and the organization as a whole has no limit until an administrator sets one.
Both are changed in the app, on Organization, Storage, by anybody whose role has "Manage storage" (`storage.manage`), which the built-in admin role has; nothing is set in `.env`.
Files people send in chat, on task comments and in a meeting's chat count against whoever uploaded them, and a forwarded copy counts against whoever forwarded it.
Profile pictures, the organization's logo and call pictures, exports and call recordings count against nobody; recordings and guests' meeting files still count in the organization's total.
At 90% a person sees an amber warning, and at 100% new uploads are refused with a message saying how much is left, while sending words, reading and downloading carry on.
Nothing is ever deleted because of a quota: lowering one below what somebody uses leaves them full, with every file kept.
A person frees space by removing a file they sent, from the file's menu in the conversation; its bytes are deleted from the bucket at once, and if storage refuses, the hourly sweep keeps trying.
Usage is summed from the file rows each time it is asked for, not kept in a counter, so it cannot drift from what is stored.
Every quota change is written to `audit_logs` with who made it, and the latest 50 show on the Storage tab.

### Drive

Every member has Drive, with My files of their own; nobody else sees what is in it, administrators included, and a meeting's guests have no Drive at all.
Drive keeps its files in the same bucket as every other file, under `org-<org>/drive/<item>/`, and nothing needs setting in `.env`.
Files in Drive count against the person who uploaded them, in the trash too, until they are deleted forever.
Large files go up in resumable parts like every other upload, so the bucket's CORS rule above covers Drive too.
Things in the trash are deleted forever, rows and bytes, by the hourly sweep 30 days after they were put there.
The same sweep throws away an upload that was started and never finished after a day, with its bytes.
If storage refuses to delete a file's bytes, the server logs `could not remove a Drive file's bytes` with the object's key, and the object is left in the bucket for you to remove by hand.

### Attendance: the LiveKit webhook

Who was in a call, and when, comes from LiveKit calling the app.
`docker-compose.prod.yml` sets this in `LIVEKIT_CONFIG`.

- **URL:** `http://teamup:8080/api/livekit/webhook`, straight to the app over the compose network.
  It does not pass through nginx, and nginx needs no route for it.
- **Signing key:** `LIVEKIT_API_KEY`.
  LiveKit signs each post with that key's secret, and the app checks it against `LIVEKIT_API_SECRET`.
  So the two values must be the same ones on both services, which `.env` ensures.

nginx does forward every `/api/` path, so the same address is reachable from the internet.
That is safe because of the signature: an unsigned post through nginx gets a 401.
Do not add an exception for it.

To check it, make a call with one person in it and look for the events.

```bash
docker compose logs livekit | grep 'sent webhook'
docker compose logs teamup | grep livekit/webhook
```

Expect `room_started`, `participant_joined`, `participant_left` and `room_finished`, each answered with status 200.
`participant_connection_aborted` with no `participant_joined` means the browser reached the signalling socket and never got media through, so check UDP 7882.
If webhooks are not arriving, calls still work, but no attendance is recorded, and scrum days read as unknown rather than marking anybody absent.

### Restarting a VM that has no fixed address

An AWS EC2 instance without an Elastic IP gets a new public address each time it is stopped and started.
A reboot from inside the machine keeps it.
If `TEAMUP_DOMAIN` is built from the address, as an `sslip.io` name is, or your DNS points at it, all of the following need redoing, and until they are done the site is unreachable or presents the wrong name.

Attaching an Elastic IP before the next stop, or pointing a real domain at it, avoids all of this, so do that if you plan to stop the VM again.
Otherwise, with `NEW` as the new name, in this order.

```bash
cd /opt/teamup
OLD=$(grep '^TEAMUP_DOMAIN=' .env | cut -d= -f2)
NEW=<the new name>

# 1. If you use your own domain, repoint its A record and wait until it resolves. An sslip.io name resolves by itself.
dig +short "$NEW"

# 2. The certificate is for the old name, and standalone mode needs port 80.
docker compose stop nginx
sudo certbot certonly --standalone -d "$NEW" -m you@example.com --agree-tos -n
sudo install -m 600 "/etc/letsencrypt/live/$NEW/fullchain.pem" certs/tls.crt
sudo install -m 600 "/etc/letsencrypt/live/$NEW/privkey.pem" certs/tls.key

# 3. Renewal. This removes the old name's certificate and its file in /etc/letsencrypt/renewal/.
#    Otherwise its renewal keeps failing, because that name no longer points here. The hooks follow whichever certificate renewed, so they need no change.
sudo certbot delete --cert-name "$OLD" -n
sudo certbot renew --dry-run

# 4. The name, which the app signs into file URLs and hands to browsers.
sed -i "s/^TEAMUP_DOMAIN=.*/TEAMUP_DOMAIN=$NEW/" .env
docker compose up -d
```

`docker compose up -d` recreates the app and nginx with the new name.
Restart LiveKit too with `docker compose restart livekit`, because it finds its public address once, at start, and calls connect and carry no sound if that is the old one.
Check with `docker compose logs livekit | grep -i nodeIP`.

To browsers this is a different site.
Everybody signs in again, enables push again, and installs the app again if they had, and links people saved to the old name stop working.

These commands have not been run on a real VM.
The renewal hooks are the ones from step 6.

### Call backgrounds and sounds

Blurring or replacing the background behind a camera happens in the browser, before the video is sent, with LiveKit's track processor and Google's MediaPipe selfie segmenter.
TeamUp serves both itself, so no call depends on a CDN and a network that blocks CDNs still works: the runtime at `/mediapipe/tasks-vision-<version>/wasm/`, copied out of `node_modules` by the build, and the model at `/mediapipe/selfie_segmenter.tflite`, kept in `web/public/mediapipe/`.
The runtime is about 9 MB a variant, 3 MB once nginx compresses it, and is fetched only by somebody who turns an effect on; its folder is named by version, so browsers keep it.
The only background pictures are the organization's own: an administrator adds them on Organization > Appearance, and they are kept in the database (`org_call_pictures`), each cut to 16:9 at most 1920 x 1080 with a small copy for the menu.
Nobody can use a picture of their own, and guests, who are not of the organization, have the blurs only.
A browser without WebGL or the media APIs the processor needs shows the button greyed out.
The same menu has colour filters (warm, cool, black and white and others), applied in the same processor, so they work with or without a background; Safari before 18 cannot draw a filtered frame and does not offer them.
MediaPipe's first run is slow, a fraction of a second with a graphics card and a few seconds without, so it is run once on a blank picture before the camera switches over: the camera keeps its plain picture meanwhile and the button shows a spinner until the effect is on screen.
A change made while the camera is off is applied when it comes back on.

Noise cancellation runs RNNoise on the microphone in the browser, in an AudioWorklet, from `@sapphi-red/web-noise-suppressor` (MIT, with RNNoise itself under BSD-3-Clause).
Its worklet and WebAssembly (about 150 KB, 115 KB compressed) are part of the build under `/assets/`, so they too come from this server and never a CDN, and are fetched only once somebody's microphone goes through them.
It is on unless a person turns it off, and the browser's own noise suppression is turned off while it runs; echo cancellation stays on.
A browser without AudioWorklet or WebAssembly, or one where it fails to start, keeps the browser's own filter and says so.

The ring of an incoming call, the ringback the caller hears, the end of a call and a new message are recorded sounds in `web/public/sounds/`, levelled to the same loudness.
The joined and knock chimes are still synthesised.
The bell in a conversation's header sets what that conversation interrupts each member with: every message, only messages that mention them, or nothing, mentions included (`channel_members.notify_level`).
Unread counts are kept whatever is chosen.

### Recording

People in a call can record it: a Start recording button in the call bar, for whoever holds the "Record calls" permission (owners, admins and managers by default).
LiveKit Egress, a separate service, joins the call's room unseen, renders it in headless Chrome as a grid at 720p, encodes an MP4 and uploads it to the files bucket under `org-<organization>/recordings/<call>/`.
The media never passes through the app.
Everybody in the call, guests included, is told the moment a recording starts, with a prompt, a notice at the top of the call and a line in the meeting chat, and people who join later are told as they join.
Recordings are listed on the call's page and in its call log, for whoever may read the call's log, whoever was in the call while it was recorded, and whoever started it.

#### Off until you turn it on, and why

Recording is off in two places, and both have to be on.

- On the server: `TEAMUP_RECORDING_ENABLED` is `false` by default, and the `livekit-egress` service of `docker-compose.prod.yml` is in the compose profile `recording`, so a plain `docker compose up -d`, and so `make deploy`, never starts it.
  While it is off, the button in a call is shown disabled with "Recording is not available on this server yet".
- In each organization: an admin turns on "Record calls" in Organization settings, Calls.
  Until then members and managers see no button, and admins see it disabled with "Turn on recording in Organization settings".

The recorder is off on a 2 vCPU / 4 GB server such as the t3.medium, on purpose.
One 720p recording takes about 1.5 to 2.5 CPUs and 1 to 2 GB of memory for Chrome and the encoder.
LiveKit alone uses about 1 CPU in a 50-camera meeting, and the app and PostgreSQL up to 1 CPU each under load, so recording a busy call on the same 2 vCPUs would starve the call being recorded, and Chrome's memory beside LiveKit's makes the out-of-memory killer likely, which drops every call.
A t3.medium's baseline is 0.4 vCPU, so every hour of recording is billed as surplus CPU credits too.
Egress also writes the MP4 to disk while it records, about 1.3 GB an hour, on the `egress-tmp` volume, and uploads it at the end.

#### Turning it on: a bigger server (option A)

1. Resize the VM to 4 vCPU / 8 GB or more, for example `c7i-flex.xlarge` or `m7i-flex.xlarge` (stop the instance, Actions, Instance settings, Change instance type, start it).
   On-demand in ap-south-1 that is roughly USD 65 to 80 a month against roughly USD 33 for the t3.medium; check the current price on the AWS pricing page before you resize.
2. Give the disk room for recordings in progress: 50 GB of gp3 or more.
3. In the server's `.env`, add:

   ```bash
   COMPOSE_PROFILES=recording
   TEAMUP_RECORDING_ENABLED=true
   TEAMUP_RECORDING_MAX_CONCURRENT=1
   TEAMUP_RECORDING_MAX_MINUTES=180
   ```

4. Start it, when nobody is in a call: `sudo docker compose -f docker-compose.prod.yml up -d` (the next `make deploy` does the same).
   `COMPOSE_PROFILES=recording` is what starts `livekit-egress`; `scripts/deploy.sh` never adds `--profile recording` itself.
5. Check it as below.

Egress is limited to 2 CPUs and 3 GB (`deploy.resources.limits`), so LiveKit keeps its own 2 CPUs.
Its `cpu_cost` agrees with that limit: one room recording costs 1.5 and Egress takes work up to 90% of its 2 CPUs, so it records one call at a time and refuses a second.
The app asks first: with `TEAMUP_RECORDING_MAX_CONCURRENT=1` a second call's start is answered "Another call is being recorded. This server records one call at a time." without asking Egress.
Raise both together, and only on a server with the CPUs for it.

#### Turning it on: a separate recording server (option B)

A second small VM (2 vCPU / 4 GB, about the same price as the t3.medium) runs only Egress, so a recording can never take CPU from a call.

1. Launch it in the same VPC and subnet as the TeamUp server, with Docker, and a security group that lets it reach the TeamUp server on 6379 and 7880, and lets the TeamUp server reach it on 9090.
2. On the TeamUp server, publish Redis and LiveKit's 7880 on the private address only, in a `docker-compose.override.yml` next to `docker-compose.prod.yml`, for example `ports: ["10.0.1.10:6379:6379"]` on `redis` and `ports: ["10.0.1.10:7880:7880"]` on `livekit`, where `10.0.1.10` is the TeamUp server's private address.
   Never publish them on the public address.
3. On the recording server, run the `livekit-egress` service from `docker-compose.prod.yml` alone, with `ws_url: ws://10.0.1.10:7880`, `redis.address: 10.0.1.10:6379` and the same `LIVEKIT_API_KEY`, `LIVEKIT_API_SECRET` and `REDIS_PASSWORD` as the TeamUp server, and with `9090:9090` published on its private address.
4. On the TeamUp server, set `TEAMUP_RECORDING_ENABLED=true` and `TEAMUP_RECORDER_HEALTH_URL=http://<recording server's private address>:9090/` in `.env`, leave `COMPOSE_PROFILES` unset, and start it as in option A.

#### Settings

| Setting | Default | What it does |
| --- | --- | --- |
| `TEAMUP_RECORDING_ENABLED` | `false` | Whether this server offers recording at all. |
| `TEAMUP_RECORDING_MAX_CONCURRENT` | `1` | How many calls the whole server records at once. |
| `TEAMUP_RECORDING_MAX_MINUTES` | `180` | The longest a recording runs before it stops by itself. |
| `TEAMUP_RECORDING_STORAGE_ENDPOINT` | empty | Where Egress uploads, as a URL, when it reaches the bucket somewhere else than the app does: `http://minio:9000` with the MinIO container. Empty for an outside bucket such as S3. |
| `TEAMUP_RECORDER_HEALTH_URL` | `http://livekit-egress:9090/` | Egress's health port, for the status page's "Recording" row. |
| `COMPOSE_PROFILES` | unset | `recording` starts the `livekit-egress` service. |

A recording also stops by itself when the call ends, after 2 minutes with nobody left in the room, and when Egress has not confirmed a start within 30 seconds.
A running recording holds a deploy as a person in a call does (`scripts/deploy.sh`).

#### Turning it off again

To stop offering it on the server, set `TEAMUP_RECORDING_ENABLED=false`, remove `COMPOSE_PROFILES=recording` from `.env`, and run `sudo docker compose -f docker-compose.prod.yml up -d --remove-orphans` when nobody is recording.
To stop one organization recording, an admin turns off "Record calls" in Organization settings; recordings already made are kept.

#### Where the files go, and how long they are kept

Files go to the same bucket as every other file (`FILES_BUCKET`, or the MinIO container), under `org-<organization>/recordings/<call>/`.
Egress is given the bucket's credentials by the app in each request, so no storage secret is in its configuration.
A recording is kept for 90 days after it ends, unless an organization admin chooses 30, 180 or 365 days, or "Keep forever", in Organization settings, Calls.
A shorter choice never deletes anything sooner than 7 days after the change, so a mistake can be undone.
Every minute the server deletes recordings past their date, and anybody who started a recording, or an organization admin, can delete one sooner.

#### Deleting a recording for good: the bucket user's permissions (AWS)

The production bucket `teamup-cognecto-files` has versioning on, so a plain delete only hides a file behind a delete marker and keeps paying for it.
The app deletes every version of a recording, which needs two permissions the IAM user `teamup-files` does not have yet.
Without them a deleted recording is still hidden from everybody and its link refused, and the app logs a warning naming `s3:ListBucketVersions` and `s3:DeleteObjectVersion`.

1. Open the AWS console, IAM, Users, and choose `teamup-files`.
2. Permissions, Add permissions, Create inline policy, and switch the editor to JSON.
3. Paste this policy, which allows listing versions only under `org-*/recordings/*` and deleting versions only of recordings:

   ```json
   {
     "Version": "2012-10-17",
     "Statement": [
       {
         "Sid": "ListRecordingVersions",
         "Effect": "Allow",
         "Action": "s3:ListBucketVersions",
         "Resource": "arn:aws:s3:::teamup-cognecto-files",
         "Condition": { "StringLike": { "s3:prefix": "org-*/recordings/*" } }
       },
       {
         "Sid": "DeleteRecordingVersions",
         "Effect": "Allow",
         "Action": "s3:DeleteObjectVersion",
         "Resource": "arn:aws:s3:::teamup-cognecto-files/org-*/recordings/*"
       }
     ]
   }
   ```

4. Next, name it `teamup-recordings-delete`, and Create policy.
5. Check it worked: record a short call, wait for it to be ready, delete it from the call's Recordings, then in the S3 console open the bucket, turn on "Show versions", and go to `org-<organization>/recordings/<call>/`: the file and all its versions are gone, with no delete marker.
   If a version is still there, the app's log has a warning saying which permission was missing.

#### How to check it works

1. The status page (`/status`) shows "Recording" as operational.
2. `sudo docker compose -f docker-compose.prod.yml ps livekit-egress` says healthy.
3. Two people and a guest in a call, record for 2 minutes and stop: everybody saw the prompt and the notice, the meeting chat has the start and stop lines, and the call's Recordings plays the file.
4. The object is in the bucket under `org-<organization>/recordings/`.
5. `sudo docker stats` during the recording keeps `livekit-egress` and `livekit` within their limits.

Egress reaches LiveKit over the compose network, but LiveKit advertises its public address (`use_external_ip: true`) for media.
If a recording ends at once as failed with a connection error, the media path from inside Docker to the public address is blocked; add the compose network's address as an internal candidate in LiveKit's `rtc` configuration and try again.

### Installing TeamUp Mail

TeamUp Mail gives an organization mailboxes on its own domains (`.scratch/mail/spec.md`).
Its engine is Stalwart, unmodified, in its own container; TeamUp drives it only over its API on the compose network and never shows its own screens to anybody (ADR 0002).
Every server ships with it off: the `stalwart`, `stalwart-db` and `unbound` services of `docker-compose.prod.yml` are in the compose profile `mail`, so a plain `docker compose up -d`, and so `make deploy`, never starts them.
With `TEAMUP_MAIL_ENGINE_URL` empty, Mail is off on the server:
the startup log says so in one line, the web app is told (`features.mail` in the answer of `/api/auth/me`) and shows no Mail anywhere (no Mail tab under Organization or Settings, no Mail in the navigation, shortcuts or What's new), every route under `/api/mail/` answers 404 with the code `mail_off` and "TeamUp Mail is not installed on this server.", and none of Mail's background workers start.
Each organization's own messages go through its mail server under Organization, Email, exactly as before.
There is no separate switch: setting the engine URL is what turns Mail on.

Nothing below is done by a deploy.
Each step is something the owner approves first (spec, "Infrastructure the owner must approve").

#### What it needs

- Outbound port 25, or a relay.
  AWS blocks outbound port 25 on EC2 until the account asks with "Request to remove email sending limitations", naming the Elastic IP and the reverse DNS name.
  Until it is lifted, Organization, Mail, Sending says the port is blocked, and mail goes out through Amazon SES or Postmark instead.
- The reverse DNS (PTR) of the Elastic IP set to the mail host name, such as `mail.cognecto.com`, with "Update reverse DNS" on the Elastic IP.
  It needs the A record first.
- The security group open for inbound TCP 25, 465, 587 and 993 from anywhere.
  143, 110, 995 and 4190 stay closed, and Stalwart's web port is never published.
  Docker's published ports bypass ufw, so the security group is the real gate.
- An A record (not a CNAME) for the mail host name, pointing at the Elastic IP.
- About 900 MB of memory: 768 MB for the engine and 128 MB for its DNS resolver, the limits in the compose file, inside the 2.4 GB free on a t3.medium.
- Outbound DNS (UDP and TCP 53) from the server to the internet, for the engine's own resolver below.

#### The settings

The secrets are already in `.env` on a server made by `scripts/new-server.sh`; on an older one, add them with `openssl rand -hex 32` (and `-hex 24` for the database password):

```
STALWART_ENGINE_SECRET=<64 hex characters>
STALWART_DB_PASSWORD=<48 hex characters>
STALWART_WEBHOOK_SECRET=<64 hex characters>
```

Then turn the engine on in `.env`:

```
COMPOSE_PROFILES=mail
TEAMUP_MAIL_ENGINE_URL=http://stalwart:8080
MAIL_HOSTNAME=mail.cognecto.com
TEAMUP_PUBLIC_IP=13.207.85.73
MAIL_TLS_CERT=/etc/stalwart/certs/fullchain.pem
MAIL_TLS_KEY=/etc/stalwart/certs/privkey.pem
```

Message bodies and attachments are kept in the Drive bucket under `mail/`, which the engine reaches with the same keys as TeamUp (`FILES_*`, or MinIO's).
With the built-in MinIO nothing more is needed; with an outside bucket, also set its endpoint as the engine reaches it:

```
MAIL_BLOB_URL=https://s3.ap-south-1.amazonaws.com
```

`STALWART_ENGINE_SECRET` is the password of `teamup-engine`, the engine's recovery administrator and the only account TeamUp signs in as; it travels only on the compose network.
`STALWART_WEBHOOK_SECRET` signs the events the engine posts to `/internal/mail/events`, which nginx refuses from outside.
`.env` is in the nightly backup, so the secrets are too.

#### The engine's DNS resolver

The engine looks every sender up in DNS blocklists (Spamhaus, DNSWL, SenderScore and others), and those refuse questions that come through a public resolver such as 1.1.1.1, 8.8.8.8 or the cloud's own.
Asked that way, each one answers "blocked" (`DBL_BLOCKED_OPENRESOLVER`, `RBL_SPAMHAUS_BLOCKED_OPENRESOLVER`, `DNSWL_BLOCKED` in a message's `X-Spam-Result`) and does nothing.
So the `unbound` service, in the same `mail` profile, is the engine's own recursive resolver: it asks the authoritative servers itself, from this server's address, and validates DNSSEC.
TeamUp switches off one list, SenderScore's reputation (`STWT_RBL_SENDERSCORE_REPUT_IP`), because it scores the shared addresses of large providers such as Gmail low; every other list stays on.
Only the engine reaches it, on the small `mail-dns` network at `10.53.53.53`, and nothing publishes port 53.
TeamUp points the engine at it with the rest of the engine's settings (`TEAMUP_MAIL_ENGINE_DNS`, set by the compose file).

If `10.53.53.48/29` overlaps a network the server already has, `docker compose up` says the pool overlaps; pick another small subnet and an address inside it in `.env`:

```
MAIL_DNS_SUBNET=10.199.53.48/29
MAIL_DNS_IP=10.199.53.53
```

To see it answer, ask Spamhaus for its test entry from inside the resolver; `127.0.0.2` is a working blocklist, `127.255.255.254` a refused one:

```sh
docker compose exec unbound drill @127.0.0.1 2.0.0.127.zen.spamhaus.org A
```

Spamhaus also refuses some cloud address ranges outright, whichever resolver asks.
If it still answers `127.255.255.254` from this server, its free Data Query Service key is the next step, and no other blocklist is affected.

#### The certificate

certbot issues one for the mail host name next to the site's, and its renewal hook copies it to `certs/mail/`, which the engine reads:

```sh
sudo certbot certonly --standalone -d mail.cognecto.com --pre-hook "cd /opt/teamup && docker compose stop nginx" --post-hook "cd /opt/teamup && docker compose start nginx"
mkdir -p certs/mail
sudo install -m 644 /etc/letsencrypt/live/mail.cognecto.com/fullchain.pem certs/mail/fullchain.pem
sudo install -m 644 /etc/letsencrypt/live/mail.cognecto.com/privkey.pem certs/mail/privkey.pem
printf '#!/bin/sh\n[ "$RENEWED_LINEAGE" = /etc/letsencrypt/live/mail.cognecto.com ] || exit 0\ninstall -m 644 "$RENEWED_LINEAGE/fullchain.pem" /opt/teamup/certs/mail/fullchain.pem\ninstall -m 644 "$RENEWED_LINEAGE/privkey.pem" /opt/teamup/certs/mail/privkey.pem\ncd /opt/teamup && docker compose restart stalwart\n' | sudo tee /etc/letsencrypt/renewal-hooks/deploy/teamup-mail.sh >/dev/null
sudo chmod +x /etc/letsencrypt/renewal-hooks/deploy/teamup-mail.sh
```

#### Starting it

```sh
docker compose up -d
docker compose logs -f teamup | grep -i mail
```

`stalwart-db` makes the `stalwart` role and database on the same Postgres and exits; the role cannot connect to `teamup`.
The engine's first start makes its tables, which takes a minute or more.
TeamUp then applies the engine's settings (the 587 listener, the bucket for message bodies, the largest message, the daily sending cap, the webhook, the certificate, the DNS resolver, and the spam filter's trust in the server's own domains, which takes effect at once without a restart) at start and every 10 minutes, changing only what differs.
The 587 listener and the bucket are taken only when the engine starts again, so restart it once after the first start, when the log says so, and before anybody turns mailboxes on:

```sh
docker compose restart stalwart
```

`/readyz` reports the engine on a line of its own, `mail-engine`, which never fails readiness: a stopped engine does not take TeamUp down.
`scripts/backup-db.sh` dumps the `stalwart` database next to `teamup` every night, and before every deploy.

Then, in TeamUp, an administrator holding "Manage mail" opens Organization, Mail, adds the domain and follows the checks.
Nothing asks for an MX change until mailboxes are on, so nobody's mail moves.
"Turn on mailboxes" waits until every check but MX is green and the engine keeps mail in the bucket; it then makes everybody's mailbox, and the MX row says where to point MX.
TeamUp never moves mail between buckets: once mailboxes hold mail, the bucket stays.

#### Upgrading the engine

The engine is pinned by tag and digest.
It moves to a new minor version only in a monthly pull request that runs the whole mail suite against it, never by hand on the server (owner decision 4).

### Web push

Phones and closed browsers are reached through their vendor's push service (Apple, Google's FCM, Mozilla, Microsoft), and every push is signed with a key pair and a contact address, the subject.
The setup wizard generates the key pair and stores it with the organization, so a normal install needs no push settings at all.

The subject is `https://TEAMUP_DOMAIN` unless `.env` says otherwise.
To give the push services an email address instead, add `VAPID_SUBJECT=mailto:someone@your-domain` to `.env` and run `docker compose up -d`.
Apple's push service refuses a push whose subject is not a real address, so the server will not start in production with a subject on `.local`, `localhost`, `.test`, `.invalid` or an `example.com` domain, or one that is neither `mailto:` nor `https://`.
Earlier versions signed every push as `mailto:admin@teamup.local`, sent as `mailto:mailto:admin@teamup.local`, and Apple refused all of them.
iPhones and Macs that had turned push on start receiving it once the server is upgraded, with nothing to do on the device, because their subscription depends on the key and not on the subject.
The server logs the subject it uses once at start-up, as `vapid_subject`.

`VAPID_PUBLIC_KEY` and `VAPID_PRIVATE_KEY` in `.env` are used only when the wizard stored no keys; the stored keys win.
Do not change the keys of a server people already use: every existing subscription was made for the old public key, and the push services refuse it signed with another.
Each browser notices the new key the next time TeamUp opens, and subscribes again by itself.

A refusal is logged as `push refused by the push service`, with the status, the push host, the start of the device's address and the push service's own `reason`.
A `404` or `410` means the device unsubscribed, and its subscription is removed at once.
A `403` from FCM or Mozilla on a device that never gets through, while other devices on the same push service do, means the subscription was made with an earlier key; after three in a row it is removed.
Apple's `BadJwtToken` is about what the server signed, usually the subject, and never removes a subscription.

### Trying it on a local network

For a phone or a second laptop on your own network, you do not need any of this.

```bash
./start.sh --lan
```

It prints the address to open.
Over plain HTTP, calls and desktop notifications do not work, because browsers grant those only on HTTPS or `localhost`.
Chat, tasks, files, presence and search work.
It sets `TEAMUP_INSECURE_COOKIES=true`, which sends the session token in clear text, so use it only on a network you trust.

For HTTPS without touching DNS, `cloudflared tunnel --url http://localhost:8080` gives you a temporary public address.
Set `TEAMUP_BASE_URL` to it and leave `TEAMUP_INSECURE_COOKIES` off.
With `TEAMUP_ENV=production` the base URL has to be `https` and cannot be `localhost`, `127.0.0.1` or `::1`; the server refuses to start otherwise, naming the setting.
The address is public while the tunnel is open, so stop it when you are done.

## What has not been verified

The test machine has no public address, so these could not be run, and the walkthrough is otherwise what was run.

- Obtaining a real Let's Encrypt certificate, and a real renewal.
  A self-signed certificate was used.
  Replacing the files and stopping and starting nginx were each tested, and these are the things the hooks do.
- Installing on a real Ubuntu VM.
  Steps 1 to 3 and the first half of step 6 were not run.
- A call between people on different networks, and STUN finding the VM's public address.
  A two-person call with fake cameras connected through `wss://.../livekit` and carried media over UDP 7882, on one machine.
- The TCP fallback on port 7881.
- Push notifications to a real device, and email through a real mail server.
- The steps under [Restarting a VM that has no fixed address](#restarting-a-vm-that-has-no-fixed-address).
- An upgrade from the image that is really live, on the real VM.
  The rehearsal used a stand-in image and a copy of the data, and a call there connected through `node_ip: 127.0.0.1` rather than a public address.
- Survival of a full VM reboot.
  `restart: unless-stopped` is set on every service, and the app was seen restarting by itself and recovering when Postgres came back.

## Status page

`https://<your address>/status` shows, to anybody and without signing in, whether each service is working now and what was down in the last 24 hours.
It is linked from the sign-in page and from the user menu, and while something is down a banner inside the app says what.
The history lives in Redis, so it survives restarts of the app but not of Redis, and a time nothing was running to record shows as "no record".
It carries no error text, host names or ports; for those, read `/readyz` from inside the network as below.

## The System page

**Organization, System** shows how hard the server is working, to whoever may change the organization's settings (`org.settings`) and nobody else; `GET /api/org/system` and `/api/org/system/history` answer 403 to anybody else.
It updates every 5 seconds while it is open:

- **Server:** processors, memory and disk of the whole server, read from `/proc` inside the app's container, which on Linux describes the machine rather than the container. "Held back by the cloud provider" is CPU steal: a burstable instance (t3) out of credit.
- **People:** online now, active in the last 24 hours (anybody whose session was renewed), and open connections.
- **Calls:** in progress, people in calls, and the biggest call against what one 2-CPU server carries (about 50 with every camera on).
- **App:** requests a minute and answer times over the last 5 minutes, and errors (5xx) in the last hour, from the app's own counters (the same ones `/metrics` serves).
- **Storage and backup:** the database's size, whether file storage answers, and the last nightly backup, which `scripts/backup-db.sh` records in the `backup_runs` table (migration `0044`).

Charts show the last 24 hours in 5-minute steps; each replica keeps a reading a minute in Redis for a day (`teamup:system:<minute>`).
Warnings appear at the top for a disk over 80%, memory over 85%, processors over 80%, CPU steal over 10%, a call of 40 or more, file storage not answering, and a backup more than 26 hours old or one that did not reach the bucket.
It does not send alerts: nobody is told unless somebody looks.

## Guests in meetings

A meeting's organizer, or an administrator, can let people from outside the organization join it: **Make a guest link** in the meeting's details in the calendar, or **Guests** at the top of the call.
There are two links: a direct one that needs no passcode, and one that asks for the six-digit passcode, for when the direct one cannot be used.
The organizer can also type outside people's email addresses when scheduling, or under **Invite by email**; they are emailed both links, and emailed again when the meeting moves or is cancelled.
Without mail set up, they are listed and the organizer copies the invitation to send it.
A guest who has joined can come back from the same browser without the passcode until the meeting ends or they are removed: the browser keeps a key, and the server only its hash.
A guest gives their name and the passcode, and comes in once somebody from the organization has started the meeting; they are shown as a guest to everybody.
The organizer can remove a guest, change the passcode, make a new link, or turn the link off, which takes every guest out.

The guest page and its two requests (`GET /api/guest/:token`, `POST /api/guest/:token/join`) need no account, so they have to be reachable from the internet like the rest of the site.
Wrong passcodes are limited to 5 in 10 minutes from one address and 50 for the link as a whole.
The address is the `X-Real-IP` the bundled nginx sets; behind another proxy, set the same header, or every guest counts as one address.
A guest's call token lasts 10 minutes and LiveKit renews it while they stay; one who was removed, or whose link was turned off, is put out again if they come back.
The note-taker hears guests and names them in the minutes, which only members receive.
`0027_meeting_guests` adds the tables, and its down migration removes every guest link; `0028_guest_invites` adds direct links, rejoin keys and email invitations.

## Meeting notes

The note-taker is off until an administrator sets it up under **Organization, Meeting notes** and turns it on.
It needs a Sarvam API key (dashboard.sarvam.ai) and a model for the minutes: a Claude, OpenAI or NVIDIA (build.nvidia.com, Nemotron) key, or the address of a model you run that serves the OpenAI chat API, such as Nemotron on vLLM or NVIDIA NIM.
Enter keys only on that page; it stores them as secrets and never shows them again.

For NVIDIA, leave the model name empty to use `nvidia/nemotron-3.5-lightning-30b-a3b`.
NVIDIA retires hosted models every few months, and a retired one answers 410.
A model name NVIDIA no longer lists is refused when it is saved, with ones it does list; a model retired after that is replaced, when the minutes are written, by the first Nemotron model NVIDIA still lists.
`curl -s https://integrate.api.nvidia.com/v1/models` lists what it offers today.

Everybody finds the minutes of the meetings they were in under **Meeting notes** in the sidebar, or on a phone at the top of **Calls**, as well as by the notification and email they get when the minutes are ready.
Administrators can also see every meeting's there.
If the minutes could not be written, everybody who was there is told, the transcript is kept, and anybody who was there can press **Write the minutes again** on the minutes page once the reason, shown there, is put right.

Two things on the server make it work:

- The TeamUp container joins calls itself, so it has to reach LiveKit's media ports (UDP 7882 and TCP 7881) at the address LiveKit gives out.
  If minutes never arrive, `docker compose logs teamup | grep notetaker` says whether it joined, whether it could hear anybody, and what Sarvam and the model answered.
- It calls `api.sarvam.ai` and your model's address over HTTPS, so outbound HTTPS must be allowed.

Cost follows speech, not meeting length: only what people say is sent to Sarvam, in clips of up to 25 seconds.
Transcripts and minutes stay in the database with the call.
`0026_meeting_notes` adds the two tables, and its down migration drops them with every transcript.

## Google Calendar

Each person can connect their own Google Calendar from the Calendar page.
Meetings in it then show on TeamUp as busy time, and TeamUp meetings they are in are added to it, and moved or removed with them.
Standing meetings are not sent, and whole-day events, events marked free and declined invitations are not read.

It is off until an administrator sets up a Google OAuth client, which `scripts/setup-google-calendar.sh` walks through.
The wizard writes three values to the server's `.env` and restarts TeamUp:

| `.env` | What it is |
| --- | --- |
| `GCAL_CLIENT_ID` | The OAuth client's ID, from Google Cloud. |
| `GCAL_CLIENT_SECRET` | Its secret. |
| `GCAL_TOKEN_KEY` | Seals each person's Google token in the database. Changing it means everybody connects again. |

The client's authorized redirect URI is `https://<your domain>/api/calendar/google/callback`.
It is a separate client from Google sign-in on purpose: setting it up does not offer "Sign in with Google".

## GitHub

An administrator connects the organization's GitHub from Organization → Integrations.
TeamUp makes its own GitHub App inside the GitHub organization, from a manifest, so there is nothing to copy by hand: the administrator names the organization, confirms on GitHub as one of its owners, and picks the repositories to install it on.
The app's keys are sealed in the database under `AUTH_SECRET`, which must therefore be set, and kept.

Each person then links the GitHub account they work with under Settings → Connected accounts.
Pull requests, reviews and commits that name a task's key (`PHO-12`, in a branch, a title or a commit message) are linked to it and move it forward: opened to In progress, waiting for review to In review, and merged to Done once every pull request on the task is merged.
Reviewers, authors and people mentioned on GitHub are notified in TeamUp.

Bitbucket is connected the same way from the same page, by an owner of the Bitbucket workspace: they make an OAuth consumer in the workspace's settings, with the callback URL and permissions the page lists, give TeamUp its key and secret, and sign in to Bitbucket.
TeamUp then adds a webhook to the workspace and lists its repositories, and everybody links their own Bitbucket account under Settings.
Bitbucket says nothing when a reviewer is added, so TeamUp compares each pull request's reviewers with the last it saw, and tells whoever is new.

Access to a project's code is asked for and given in TeamUp, under Projects.
Somebody asks for read or write access to a project; administrators are told, and approve or decline.
Approved, TeamUp gives the account they linked on GitHub or Bitbucket that access on each repository of the project: GitHub adds a member of the organization directly and sends anybody else an invitation, and Bitbucket can only give a repository to somebody who is already a member of the workspace.
An administrator can also give or remove access directly, and every step, including somebody added on GitHub by hand, is kept in the access history.

A task can start its own branch: on the task, Start development makes `pho-12-<title words>` on one of its project's repositories, from the default branch or another, and links it to the task.
Only somebody with write access to that repository through the project may do it; anybody else is offered to ask for write access instead.
The branch is made by the connection, so the GitHub App needs Contents: Read and write, and the Bitbucket consumer Repositories: Write.
An app made before branches came in has Contents: Read only: an owner of the GitHub organization changes it to Read and write under the app's Permissions & events, and approves the change for the installation.
For Bitbucket, a workspace owner ticks Repositories: Write on the consumer and signs in to Bitbucket again from Organization → Integrations.

A task made with no project, research or a bug being looked into, can be moved into a project later and takes the project's key: TASK-7 becomes PHO-31.
Its comments, history and files stay with it, and branches and commits that name the old key still link to it.

GitHub sends its events to `https://<your domain>/api/integrations/github/hook/<key>`, so the server must be reachable from the internet.

## Troubleshooting

These are all things that were hit while testing this guide, except the last three, which come from earlier work.

| Symptom | Cause |
| --- | --- |
| `pull access denied for minio/minio` | Those images were removed. Use the compose file from this repository, or see [Object storage](#object-storage). |
| `ghcr.io/...teamup.sh: denied` | No image has been published. Run `docker compose build teamup`. |
| `required variable ... is missing a value` | A setting is missing from `.env`, or you are not in `/opt/teamup`. |
| `teamup` shows `unhealthy` on a new install | Expected until the wizard finishes, because it creates the bucket. `docker compose exec -T nginx wget -qO- http://teamup:8080/readyz` says which check fails. |
| `service "migrate" didn't complete successfully` and a 502 | Read `docker compose logs migrate`. `no migration found for version N` means the image is older than the database. See [rollback](#rolling-back). |
| `relation "signing_keys" does not exist` | The server started on a database with no schema, so migrations did not run. Start it with `docker compose up -d` rather than running the image by hand. |
| `docker compose run teamup migrate up` starts a server | You have an image built before this was fixed. Rebuild it. |
| `TEAMUP_AUTH_SECRET does not match` and restarts in a loop | `.env` is not the one this database was created with. Restore the original. |
| `pg_restore: error: connection to server on socket` | Postgres was still doing its first start. Use `docker compose up -d --wait postgres`. |
| A change to `nginx.conf` has no effect | `git checkout` replaces the file, and a running container keeps the old one until it restarts. `nginx -s reload` is not enough. Run `docker compose restart nginx`. |
| Compose appears to hang starting LiveKit, and memory runs out | A wide UDP range was added to the ports. Keep the single port. |
| WebSocket 403, `request Origin ... is not authorized for Host` | nginx is published on a port other than 443, and `$host` in `nginx.conf` drops the port. Publish 443, or pass `$http_host` in the `/ws` location. |
| A person still sees the old version after an upgrade | Expected until they press **Reload**. A tab from before the upgrade to migration 0024 has no such offer: close every TeamUp tab and open it again. |
| `participant_connection_aborted` in the LiveKit log and nothing in the call log | The browser got no media through. See [the webhook note](#attendance-the-livekit-webhook). |
| `failed to start recording` | Recording is not in this stack. See [Recording](#recording). |
| "Login failed" for everybody, from one office | The login burst of 50 has been used up from one address, or nginx sees everybody as one address. See the [checklist](#security-checklist). It refills at one attempt every 6 seconds. |
| Sign-in returns to the login page | The session cookie was discarded, because the site is on plain HTTP. |
| A call connects but nobody hears anything | UDP 7882 is not open, or LiveKit advertises an address nobody can reach. `docker compose logs livekit \| grep -i nodeIP` shows what it settled on. |
| No push reaches iPhones, and the log says `push refused` with `BadJwtToken` | The subject is one Apple refuses. See [Web push](#web-push). |
| Nothing arrives without a refresh | The WebSocket is not connecting. Check that a proxy in front of nginx, if any, passes `Upgrade` and `Connection` on `/ws`. |
