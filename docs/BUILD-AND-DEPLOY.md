# Build and deploy

How a change gets from your machine to the live server, and back if it has to.
Setting up a server for the first time is [DEPLOYMENT.md](DEPLOYMENT.md); this page assumes one exists.

## The flow

```mermaid
flowchart TD
  A[Change on a branch] --> B[make check on your machine<br/>web, Go and browser tests]
  B --> C[Push, open a pull request]
  C --> P[CI on the pull request:<br/>every check]
  P --> E[Review and merge to main]
  E --> D[CI on main: every check again,<br/>image built beside them, tagged when green]
  D --> F[make deploy-check]
  F --> G[make deploy<br/>the latest main]
  G --> H{Site answers,<br/>status page green?}
  H -- yes --> I[Look at what changed<br/>on a phone and a computer]
  H -- no --> J[Roll back]
```

| Step | Command | Changes anything? |
| --- | --- | --- |
| Check everything locally | `make check` | No |
| See what is on the server | `make deploy-check` | No |
| Deploy the latest `main` | `make deploy` | Yes: backs up, builds, migrates, restarts |
| Roll back to an earlier commit of `main` | `make deploy ARGS="--ref <commit>"` | Yes |
| Move to a new address | `make deploy ARGS="--domain new.example.com"` | Yes, and gets a certificate |
| Deploy during the day, an urgent fix | `make deploy ARGS="--now"` | Yes; normally a deploy is booked for 20:00 India time |
| Deploy while people are in calls | `make deploy ARGS="--now --during-calls"` | Yes; normally a deploy waits up to 30 minutes (`--wait`) for calls to end |

## What gets built

TeamUp ships as **one Go binary with the web app compiled into it**, and in production as one Docker image holding that binary.

```mermaid
flowchart LR
  W["web/ (React)"] -- "pnpm build" --> D["cmd/teamup/web/dist"]
  D -- "go:embed" --> B["teamup binary"]
  G["internal/, cmd/, migrations/"] --> B
  B -- "Dockerfile" --> I["image teamup:&lt;commit&gt;"]
```

| Build | Command | Notes |
| --- | --- | --- |
| Binary | `make build` | Builds the web app, then the server, into `bin/teamup` |
| Image | `docker build -t teamup:$(git rev-parse --short HEAD) .` | What the server runs; `scripts/deploy.sh` builds it on the server |
| Binaries for Linux amd64 and arm64 | `make build-all` | |

Two things are fixed at build time and not at run time:

- **The web app**, because it is embedded. Changing a `.tsx` file means a new binary or image.
- **`VITE_LIVEKIT_URL`**, where browsers connect for calls. In production nginx serves LiveKit under `/livekit` on the same address, so it is left empty there; the test build sets it from `web/e2e/test-services.env`.

The migrations are in the binary too: `teamup migrate up` applies them, and in production a short-lived `migrate` container runs it before the server starts.
If a migration fails the server does not start, so a half-migrated database never serves traffic.

## Continuous integration

`.github/workflows/ci.yml` runs on every pull request to `main`, on every push to `main` (a merge), and by hand from the Actions tab.
The repository is public, so Actions minutes are free.
A pull request's run is the check it gets before review; you can still run `make check` on your own machine, which runs the same checks against the same real services.
A newer push to the same pull request, or to `main`, cancels the run before it.

On `main` the server image is built at once, beside the tests, and pushed to GHCR by digest with no tag, so nothing can deploy it yet.
When every check has passed, the `publish` job tags it `sha-<commit>`, which takes seconds, and only that tag is deployed.
So the image is ready the moment the tests are, and only a green `main` ever reaches the server.

### Urgent fixes

Merge urgent fixes together, after each pull request's own run has passed.
Merging one, then another a few minutes later, cancels the first run on `main` part way through and starts again, which cost 16 minutes on 24 December.

| Job | What it checks |
| --- | --- |
| Frontend | ESLint, Vitest, and the production build, which is also the type check |
| Lint (Go) | gofmt and `go vet` (golangci-lint runs in `make check`) |
| Test (Go) | Every Go test against real Postgres, Redis, MinIO and LiveKit, with the race detector; fails if any test skipped or if tests went missing |
| Vulnerabilities (Go) | govulncheck on code the binary can reach |
| Build | The binary for linux/amd64 and linux/arm64 |
| Docker image (build only) | The container image builds from a clean checkout |
| Helm chart | `helm lint` |
| Browser tests (1/4 to 4/4) | Every Playwright test against the real stack, as `make e2e` runs them, split by file across four machines that run at the same time |
| Image scan (Trivy) | Known critical or high vulnerabilities with a fix available, in the image's Alpine packages and the Go modules in the binary |

The browser tests run in eight parts of about the same time, from the time each spec file took in CI (`web/e2e/shard-times.json`); `node web/e2e/shards.mjs --plan 8` shows them.
To run one part locally, as CI does: `make e2e ARGS="$(node web/e2e/shards.mjs 2 8)"`.
When the parts drift apart, as new specs are added, `make e2e-times` rewrites the times from the latest green run on `main`; commit the file it changes.

CI does not deploy.
A pushed `v*` tag runs `release.yml`, which builds release binaries and images; releases are no longer published publicly.

**Only `main` is deployed.**
Work happens on branches and reaches the server by being merged to `main` and pushed.
`scripts/deploy.sh` deploys `main` as it is on GitHub, and refuses any commit that is not on it, so what runs is always something everybody can see.

## Deploying

### Once, on your machine

```bash
cp .deploy.env.example .deploy.env      # never committed; .gitignore has it
```

Fill in who to ssh in as and the key.
If your network's IPv6 route to the server is unreliable, set `TEAMUP_DEPLOY_IPV4=1`.
Then `make deploy-check` should print the server's current image and address.

### Every time

```bash
# after the change is merged to main and pushed
make deploy-check
make deploy
make deploy ARGS="--env .deploy.acme.env"   # another server, such as one scripts/new-server.sh set up
```

Every finished change ships this way once it is on `main`: the live setup is the organization's real workspace, so it runs what `main` has.

What `scripts/deploy.sh` does:

1. Fetches `main` from GitHub and takes the **committed** tree of its latest commit, or of the earlier commit of `main` given with `--ref`; a commit that is not on `main` is refused, and nothing uncommitted is ever deployed.
2. Checks the server looks like a TeamUp install.
3. Decides when: deploys go out between 20:00 and 08:00 India time (`TEAMUP_DEPLOY_WINDOW`, `TEAMUP_DEPLOY_TZ`).
   One asked for during the day is copied to the server and booked there, as a systemd timer, for 20:00, replacing any deploy booked before it; `--now` sends it at once.
4. Copies the tree to the server, keeping the server's `.env`, `certs/`, `backups/` and `backup.sh`.
5. On the server: downloads the image GitHub built for the commit, `ghcr.io/<repository>:sha-<commit>` (the `publish` job in `.github/workflows/ci.yml`, after `main`'s checks pass), and tags it `teamup:<commit>`.
6. Waits until nobody is in a call, checking once a minute for up to 30 minutes (`--wait`), and gives up, changing nothing, rather than cut a call short; `--during-calls` skips the wait.
   A call being recorded holds the deploy the same way until its file is saved, even when nobody is left in its room, so a deploy waits for a running recording as it waits for a call.
   On 16 November a deploy during a call made a shared screen stutter and voices break: building the image took both of the server's CPUs from the call server for four minutes, and the restart made everybody reconnect at once.
7. Runs `./backup.sh` if the server has one, unless you pass `--no-backup`; builds the image on the server only if none was downloaded; starts it (migrations first, the server only if they pass); then reloads nginx, which lets open connections finish where a restart dropped them.
8. Waits for the server to report healthy, then checks `/`, `/healthz` and `/api/status` answer over HTTPS.
   A server that is not reported healthy in time ends the server side with exit code 5 and says so, where it used to count as done.
   Exit 5 does not decide the deploy on its own, because a slow start is often a working site: your laptop runs the same site check anyway.
   If the site answers, the deploy counts as done (the report says it was slow to start) and the command exits 0; if not, it is failed and the command exits non-zero.
   A deploy booked for the window has no laptop to check, so the server curls the site's `/healthz` itself (through the configured domain, or through its own address when there is none) before deciding.
   Any other non-zero exit of the server side still stops the command at once, without the site check.
9. Tells a feed in TeamUp how it went, when `.deploy.env` names one (see the next section).

The long part runs on the server under `nohup`, so a dropped ssh connection does not stop a deploy halfway.
Its log is `/tmp/teamup-deploy.log` on the server.

### What people notice

The site is unavailable for about 15 to 20 seconds while the containers restart, and everybody's live connection drops and comes back by itself.
Open tabs are never reloaded; each offers **A new version of TeamUp is available** once nobody in that tab is in a call.
A deploy that recreates LiveKit's container ends calls in progress; one that only changes TeamUp does not.

### After deploying

- The status page, `https://<address>/status`, says everything is working.
- Sign in, and use what changed, on a phone and on a computer.
- For a migration, `docker compose logs migrate` on the server ends `version <old> -> <new>`.

### A new address

A server without a fixed IP (an Elastic IP on AWS, or your own domain) gets a new public address every time it is stopped and started.
TeamUp, its certificate and LiveKit all need to know the address, so:

```bash
make deploy ARGS="--domain <new address>"
```

That also gets a certificate with certbot, installs it, points TeamUp and LiveKit at the new address, and removes the old certificate's renewal.
With no domain of your own, `<a>-<b>-<c>-<d>.sslip.io` resolves to the IP `a.b.c.d` and can get a certificate.
Everybody signs in again at the new address.
A fixed address avoids all of this.

### Installing TeamUp Mail

A deploy never starts TeamUp Mail's engine and needs no new setting: its services are in the compose profile `mail`, and with `TEAMUP_MAIL_ENGINE_URL` empty the app says mail is not installed and sends each organization's messages as before.
Turning it on is a step on the server, after the owner approves the infrastructure it needs; `docs/DEPLOYMENT.md`, "Installing TeamUp Mail", gives the profile, the secrets, the ports, the certificate and the PTR record.
The engine (Stalwart) is pinned by tag and digest, and moves to a new minor only in a pull request that runs the whole mail suite against it.
CI's Go job runs that suite against the same image, started by `scripts/stalwart/test-engine.sh`, as `scripts/test-services.sh up` does locally.

### Virus scanning

ClamAV runs in its own compose profile, `clamav`, which needs the server resized to t3.large first (`.scratch/mail/spec.md`, section 11).
A deploy does not turn it on; these settings in `.env` do, together with `COMPOSE_PROFILES=mail,clamav`:

- `TEAMUP_CLAMD_ADDR=clamav:3310`: the scanner every upload, attachment and imported message goes through; empty stores files unscanned, as before.
- `TEAMUP_CLAMAV_MILTER=clamav:7357`: put in front of the mail engine, so mail from outside and mail sent is scanned too; empty puts none.
  The server refuses to start with either set to something that is not a host and port, and warns when the milter is set without the scanner.
- `TEAMUP_CLAMAV_MILTER_CHECK`, empty by default: where the server itself opens the milter's port to see that it answers.
  Empty is `TEAMUP_CLAMAV_MILTER`, which is right whenever the server and the mail engine reach the milter at the same address, as in production; it is set only where they do not, as in the test services.
- `TEAMUP_SWEEP_UNHELD`, `log` by default: what the daily sweep does with stored files no record holds (uploads never finished, and old upload keys written again).
  `log` names each in the server's log and touches nothing; `move` moves each to `trash/` in the bucket, where it is deleted after 30 days; `off` does nothing.
  Start with `log`, read a few days of "an object nobody holds" lines, and switch to `move` only when every one named is truly nobody's.
  A run that would move more than 1000 files, or more than a tenth of what it listed (as a database restored from an old copy would make it), moves nothing and says so in the log.
- The server looks at the scanner and the milter every 30 seconds; if either has not answered for 10 minutes, everybody holding mail.manage is told once, and once more when it answers again, and once when its signatures are more than 3 days old.
  Organization, Mail, "Virus scanning" shows what it last saw and what was blocked in the last 30 days.
- `TEAMUP_MAIL_REQUIRE_SCANNER`, true by default: "Turn on mailboxes" is refused until the scanner and the milter answer.
  The owner's trial server sets it to `false` until it is resized; every customer's keeps it true.
- `TEAMUP_SCAN_SPOOL_DIR`: where files are copied to be scanned; `docker-compose.prod.yml` sets it to the `scan-spool` volume, because `/tmp` in the container is memory.
- `TEAMUP_VIRUS_SCAN_MAX_BYTES`, 256 MiB by default: a larger file is stored unscanned, with "This file was too large to check for viruses." above its Download; the server refuses to start with it above clamd's `StreamMaxLength` (260M).

Deploy the version with migration 0100 (the first with virus scanning) when nobody is uploading.
From then on a file is recorded as a checked copy that no upload URL can write to.
A file the old version recorded in the 15 minutes before is recorded at the key its upload URL wrote to, which that URL can still write to until it expires, and keeps a NULL scan mark, as every file from before stage 11 does.

## Telling TeamUp about a deploy

A feed turns what a script reports into a card in a channel, a person's feed or a team's.
`scripts/deploy.sh` reports to one, so the people who care hear about a deploy without watching a terminal.

1. In TeamUp, open the channel's settings, Feeds, and create a feed.
   Copy its URL: it holds a secret, and it is shown once.
2. Put it in `.deploy.env`, which is never committed:

   ```bash
   TEAMUP_DEPLOY_NOTIFY_URL=https://teamup.example.com/api/hooks/<the feed's secret>
   #TEAMUP_DEPLOY_NOTIFY_SECRET=       # only when the feed asks for a signature
   #TEAMUP_DEPLOY_NOTIFY_PROJECT=teamup
   #TEAMUP_DEPLOY_NOTIFY_ENVIRONMENT=production
   ```

   Unset, deploys report nothing.

What is reported, and by whom:

| Event | When | Sent by |
| --- | --- | --- |
| `deploy.booked` | a deploy asked for outside the window is booked; the text says when, and that it is a rollback when it is one | your laptop, once the booking succeeded |
| `deploy.done` | the server side ended well, and the commit is the latest `main`; or it ended with 5 (slow to start) and the site answers | the server; your laptop (or, for a booked deploy, the server) after a slow start |
| `rollback.done` | the same, when `--ref` deployed an earlier commit of `main` | the same |
| `deploy.failed` | the server side ended any other way, with the reason; or the site did not answer afterwards, including after a slow start | the server; your laptop for the site check |

The reasons the server gives are: it could not tell whether anybody was in a call, people were still in calls after the wait and nothing was changed, or the exit code and where its log is.
A new version that was not reported healthy in time is failed only when the site check fails too, and the reason then says both.
Failures and rollbacks notify the channel's members on their phones; the others only post.

Nothing is posted while a deploy waits for calls to end, and nothing for `--check`.
A report that cannot be sent never fails a deploy and never holds it up for more than a few seconds: the server's own result is the deploy's result.

How it works, so you can trust it:

- Your laptop copies its own `scripts/teamup-notify` to `~/.teamup-deploy-notify.d/teamup-notify` on the server, a directory only the deploy user can write (mode 700; a symlink found there is removed, not followed), and writes the feed's address and key to `~/.teamup-deploy-notify.env` there (mode 600).
  Both travel through ssh's standard input, never in a command line.
  Your laptop's copy is used, so a rollback to a commit older than the command still reports.
  The command is never put in `/tmp`, where another local user could plant or swap it and have it run as the deploy user, who has `sudo`.
  The server's script runs it only when it and its directory belong to the deploy user, are not symlinks and are not writable by anybody else.
- A deploy without `TEAMUP_DEPLOY_NOTIFY_URL` removes that file, so an old address never reports a later deploy.
- The server's script reports from its exit trap, after it has written `/tmp/teamup-deploy.done`.
  Each report has an id made of the commit, the event and the start time, so a repeat never posts twice.

### `teamup-notify` on your own servers

The same command reports anything else a VM does, such as a rollback script.
It is one POSIX `sh` file that needs only `curl`, and `openssl` when it signs.
A TeamUp server hands it out, so a VM gets it with:

```bash
curl -fsSL https://teamup.example.com/teamup-notify -o /usr/local/bin/teamup-notify
chmod +x /usr/local/bin/teamup-notify
```

Put the feed's settings in `/etc/teamup-notify.env` (`KEY=VALUE` lines, read and never run, so mode 600 is enough):

```bash
TEAMUP_NOTIFY_URL=https://teamup.example.com/api/hooks/<the feed's secret>
TEAMUP_NOTIFY_PROJECT=billing-api
TEAMUP_NOTIFY_ENVIRONMENT=production
#TEAMUP_NOTIFY_SECRET=       # sign the body, when the feed asks for it
#TEAMUP_NOTIFY_HEADER=X-Token: value
```

Then:

```bash
teamup-notify deploy.done --version 1.4.2 --from 1.4.1 --duration 130
teamup-notify rollback.done --version 1.4.1 --from 1.4.2
teamup-notify deploy.failed --text "migration 74 failed"
```

A `systemd` unit can report its own failure with `OnFailure=` pointing at a small unit whose `ExecStart` is `teamup-notify deploy.failed --text "%i failed"`.
`teamup-notify --help` lists every option; `--dry-run` shows the JSON without sending it.
The settings come from the flags, then the environment, then the first config file that exists of `$TEAMUP_NOTIFY_CONFIG`, `/etc/teamup-notify.env` and `~/.config/teamup-notify.env`.

| Exit code | Meaning |
| --- | --- |
| 0 | accepted, or the feed already had it |
| 2 | usage: unknown option, no event, a bad event name, or a secret with no `openssl` to sign it |
| 3 | not configured: no feed URL |
| 4 | the feed refused it: 404 (the URL was replaced or deleted), 401 (signature or header), 400, 413 |
| 5 | could not deliver: no answer, a 5xx or 429, after three attempts |

It tries up to three times, waiting 2 and then 5 seconds (or the `Retry-After` the feed sends, up to 30 seconds), always with the same delivery id, so a retry never posts twice.

### The feed's URL and the logs

The feed's secret is the last part of its URL, so `nginx.conf` logs those requests as `/api/hooks/:token` (the `hooks` log format), and caps their body at 2 MiB.
nginx's error log can still name the full path when an upstream fails, so treat that file as sensitive, and replace the feed's URL in its settings if it ever leaks.

## Rolling back

Every deploy leaves the previous image on the server; `docker images teamup` lists them.
Do not run `docker image prune -a` on the server, because it deletes them.

**If the bad version added no migration**, point back at the previous image:

```bash
cd /opt/teamup
sudo sed -i 's/^TEAMUP_IMAGE=.*/TEAMUP_IMAGE=teamup:<previous commit>/' .env
sudo docker compose up -d
```

**If it added migrations**, the old version refuses to start on the newer database, on purpose.
Either step the migrations back with the new image first, or restore the backup taken before the deploy.
[DEPLOYMENT.md, Rolling back](DEPLOYMENT.md#rolling-back) has both, tested, and what each loses.
Read the `.down.sql` files before running them.

Or deploy the previous commit forward again: `make deploy ARGS="--ref <previous commit>"` works when no migration is involved.

## Rules that keep this safe

- No server address, key or `.env` value in any commit, issue or pull request, even though the repository is private now.
  `.deploy.env` is ignored for that reason.
- Tag images by commit and never deploy `latest`, so you always know what is running and what to go back to.
- Back up before anything with a migration; `scripts/deploy.sh` does it when `backup.sh` exists.
- Secrets are entered on the server or in the app's own settings (for example Organization, Email), never pasted into chat, tickets or commits.
