# Every base image is pinned by digest, with its tag kept beside it for the
# reader and for Dependabot, so a rebuild of the same commit starts from the
# same bytes and a tag that is moved or hijacked upstream cannot change it.

# SPA stage
#
# Node runs on the build machine's architecture: the output is the same files
# whichever image they end up in.
FROM --platform=$BUILDPLATFORM node:26-alpine@sha256:5f34ae846dc28d3666d2929d94301a3cf79ca946c36f467525ee869dfb171e33 AS web

# The exact version web/package.json names in packageManager, so the image
# resolves the lockfile the same way CI and every developer do.
RUN npm install -g pnpm@9.15.9

WORKDIR /src/web
# The workspace file and each package's manifest, so the install layer stays
# cached until a dependency changes (web/packages/ui is the shared library).
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
COPY web/packages/ui/package.json ./packages/ui/
# Fixes to dependencies, applied as they are installed (package.json, patchedDependencies).
COPY web/patches ./patches
RUN pnpm install --frozen-lockfile
COPY web/ ./
# Vite writes to ../cmd/teamup/web/dist, which is what the Go binary embeds.
RUN pnpm build

# Build stage
#
# Pinned to the build machine's own architecture and cross-compiled with
# GOARCH. Building `--platform linux/arm64` the ordinary way would run this
# stage under QEMU, which is slow, and the hardcoded `GOARCH=amd64` it used to
# carry would then have put an amd64 binary inside an arm64 image.
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS builder

# Supplied by buildx, one value per requested platform.
ARG TARGETARCH

# Stamped into the binary by the release workflow; `dev` when built by hand.
ARG VERSION=dev
ARG COMMIT=dev
ARG BUILD_DATE=unknown

WORKDIR /app

# No extra packages: the build is CGO_ENABLED=0, so no C toolchain; the
# version comes in as build arguments, not from git (.git is not even in the
# build context); and modules come from the Go module proxy.

# Download Go dependencies
COPY go.mod go.sum ./
RUN go mod download

# Copy source code, and the SPA built above.
COPY . .
COPY --from=web /src/cmd/teamup/web/dist cmd/teamup/web/dist

# Build Go binary
WORKDIR /app
RUN CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH} go build \
    -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${BUILD_DATE}" \
    -o /teamup ./cmd/teamup
RUN mkdir /scan-spool

# Runtime stage (distroless for minimal attack surface)
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab

COPY --from=builder /teamup /teamup
COPY --from=builder /app/migrations /migrations
# Where files are copied to be scanned for viruses (TEAMUP_SCAN_SPOOL_DIR):
# made here, owned by the user the server runs as, so the named volume
# docker-compose.prod.yml mounts on it starts out writable by that user.
COPY --from=builder --chown=65532:65532 /scan-spool /var/lib/teamup/scan-spool

EXPOSE 8080

USER nonroot:nonroot

# Split so that `docker compose run teamup migrate up` runs the migrate command.
# With "server" in the entrypoint it ran the server, which then fails on the
# schema the command was meant to create.
ENTRYPOINT ["/teamup"]
CMD ["server"]
