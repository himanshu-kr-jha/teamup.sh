# Services for the real-stack browser specs

`meetings.spec.ts` needs a real LiveKit that calls the server's webhook, and the Go integration tests need the same containers.
`test-services.env` holds the ports, `run-meetings.sh` runs the suite.

**Start them with one command**, which creates any that are missing and migrates the test database:

```bash
scripts/test-services.sh up        # or: make test-services
scripts/test-services.sh status
scripts/test-services.sh down      # removes them and their data
```

Then `make test-go` and `make e2e` run against them.
The rest of this page is what that script does, for when something needs looking at by hand.

```bash
# The frontend is embedded in the binary and fixes LiveKit's address at build time, so source the env first.
. web/e2e/test-services.env && make build
web/e2e/run-meetings.sh          # everything
web/e2e/run-meetings.sh e2e/meetings.spec.ts -g "Knock"
. web/e2e/test-services.env && go test ./...      # same services for Go
```

`go test` clones the database named by `TEAMUP_TEST_DATABASE_URL`, so after adding a migration bring that template up to date, or every database test fails on a missing table:

```bash
. web/e2e/test-services.env && TEAMUP_DATABASE_URL="$TEAMUP_TEST_DATABASE_URL" go run ./cmd/teamup migrate up
```

## The containers

Names are `teamup-cal-test-{pg,redis,minio,livekit}`; do not stop ones you did not start.
Postgres on 55461, Redis 55462, MinIO 55463, LiveKit signalling 55464, ICE over one TCP port (55465) and one UDP port (55466).
Never publish a UDP range.

```bash
docker run -d --name teamup-cal-test-livekit \
  --add-host host.docker.internal:host-gateway \
  -p 127.0.0.1:55464:7880 -p 127.0.0.1:55465:55465/tcp -p 127.0.0.1:55466:55466/udp \
  -e LIVEKIT_CONFIG='
port: 7880
rtc:
  tcp_port: 55465
  udp_port: 55466
  use_external_ip: false
  node_ip: 127.0.0.1
keys:
  "devkey": "devsecret"
webhook:
  api_key: "devkey"
  urls:
    - http://host.docker.internal:18470/api/livekit/webhook
' livekit/livekit-server:v1.14.0@sha256:b0d5e14b41154c43a4b0128f58f82be2aa2ed1eaddbc4bb9aec2913b4fc23df2
```

Mailpit stands in for a mail server for `meetings.y-mail.spec.ts`: SMTP on 55480, its API on 55481.

```bash
docker run -d --name teamup-cal-test-mailpit -p 127.0.0.1:55480:1025 -p 127.0.0.1:55481:8025 \
  axllent/mailpit:v1.21.8 --smtp-auth-accept-any --smtp-auth-allow-insecure
```

The recorder (LiveKit Egress, `teamup-cal-test-egress`) is for `meetings.y-recording.spec.ts`; `scripts/test-services.sh up` starts it with the configuration it needs.
It runs on the host's network (`--network host`) and reaches LiveKit, Redis and MinIO on their published ports, as the browsers and the server under test do.
Inside LiveKit's own network namespace its Chrome never reached LiveKit's media on 127.0.0.1, and every recording ended "Start signal not received".
Its template and health ports are 55467 and 55468, moved with the slot like the rest.

The webhook URL is the one thing that ties LiveKit to the server under test: the container posts to port **18470** on the host, so the server must listen there (`E2E_PORT`, default 18470 in `test-services.env`).
It was 55470 until 20 Nov 2026; a LiveKit container made before then still posts there, so run `scripts/test-services.sh down` and `up` once.
`run-meetings.sh` refuses to start if the container's config names another port.
If it is wrong anyway, the attendance specs fail with `WEBHOOKS NEVER ARRIVED`, which is a setup fault and not a product bug.
On Linux the container reaches the host through `host.docker.internal:host-gateway`.
