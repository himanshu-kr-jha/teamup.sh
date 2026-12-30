#!/usr/bin/env bash
#
# Sets up the monitoring server, run on that machine from a copy of this
# folder (docs/MONITORING.md, "Day one"). Safe to run again: it keeps .env,
# the certificate and the data, and only starts what is not running.
#
#   ./setup.sh                 install Docker if needed, get the certificate, start
#   ./setup.sh --self-signed   a self-signed certificate instead, for a trial
#                              with no DNS name (collectors then need
#                              TEAMUP_MONITOR_TLS_VERIFY=false)
#
# What it does, in order: installs Docker (with log rotation) when it is not
# there, adds 2 GB of swap on a machine with none, writes .env from
# .env.example with a strong administrator password when there is no .env,
# gets a Let's Encrypt certificate for OO_DOMAIN (port 80 must be open to the
# internet for that minute), starts OpenObserve, nginx and the renewer, and
# checks that https://OO_DOMAIN/healthz answers.
set -euo pipefail
cd "$(dirname "$0")"

SELF_SIGNED=0
for arg in "$@"; do
  case "$arg" in
    --self-signed) SELF_SIGNED=1 ;;
    -h|--help) awk 'NR==1{next} /^#/{sub(/^#[[:space:]]?/,""); print; next} {exit}' "$0"; exit 0 ;;
    *) echo "Unknown option: $arg (try --help)" >&2; exit 2 ;;
  esac
done
die() { echo "setup: $*" >&2; exit 1; }
step() { printf '\n== %s\n' "$*"; }

SUDO=""
[ "$(id -u)" = 0 ] || SUDO=sudo

step "Docker"
if ! command -v docker >/dev/null 2>&1; then
  $SUDO mkdir -p /etc/docker
  if [ ! -s /etc/docker/daemon.json ]; then
    printf '{\n  "log-driver": "json-file",\n  "log-opts": { "max-size": "50m", "max-file": "3" }\n}\n' | $SUDO tee /etc/docker/daemon.json >/dev/null
  fi
  curl -fsSL https://get.docker.com | $SUDO sh >/dev/null
fi
DOCKER=(docker)
docker info >/dev/null 2>&1 || DOCKER=($SUDO docker)
"${DOCKER[@]}" compose version >/dev/null || die "Docker Compose is missing (sudo apt-get install docker-compose-plugin)"
echo "  $("${DOCKER[@]}" compose version)"

if [ "$(awk '/SwapTotal/ {print $2}' /proc/meminfo)" = 0 ] && [ ! -e /swapfile ]; then
  step "Swap (2 GB, for the odd large search on a 2 GB machine)"
  $SUDO fallocate -l 2G /swapfile && $SUDO chmod 600 /swapfile && $SUDO mkswap /swapfile >/dev/null && $SUDO swapon /swapfile
  grep -q '^/swapfile ' /etc/fstab || echo '/swapfile none swap sw 0 0' | $SUDO tee -a /etc/fstab >/dev/null
fi

step "Settings"
if [ ! -f .env ]; then
  umask 077
  sed "s/^OO_ROOT_PASSWORD=.*/OO_ROOT_PASSWORD=Oo-$(openssl rand -hex 16)-A1/" .env.example > .env
  echo "  wrote .env from .env.example with a new administrator password; edit OO_DOMAIN and the bucket, then run this again"
  exit 0
fi
set -a; . ./.env; set +a
[ -n "${OO_DOMAIN:-}" ] && [ "$OO_DOMAIN" != monitor.example.com ] || die "set OO_DOMAIN in .env"
[ -n "${OO_ROOT_PASSWORD:-}" ] || die "set OO_ROOT_PASSWORD in .env (or delete .env to have one made)"
if [ "${OO_STORAGE:-s3}" = s3 ] && [ -z "${OO_S3_BUCKET:-}" ]; then
  die "set OO_S3_BUCKET in .env, or OO_STORAGE=disk for a trial without a bucket"
fi
echo "  $OO_DOMAIN, storage ${OO_STORAGE:-s3}${OO_S3_BUCKET:+ (bucket $OO_S3_BUCKET)}"

step "Certificate"
LIVE="letsencrypt/live/$OO_DOMAIN"
if [ -s "$LIVE/fullchain.pem" ]; then
  echo "  already there: $LIVE"
elif [ "$SELF_SIGNED" = 1 ]; then
  # This folder's own user when it can write here; certbot's files are root's.
  W=""
  [ -w . ] || W="$SUDO"
  $W mkdir -p "$LIVE"
  $W openssl req -x509 -newkey rsa:2048 -nodes -days 365 -subj "/CN=$OO_DOMAIN" \
    -addext "subjectAltName=DNS:$OO_DOMAIN" -keyout "$LIVE/privkey.pem" -out "$LIVE/fullchain.pem" 2>/dev/null
  echo "  self-signed, for a year"
else
  if [ -n "${OO_CERT_EMAIL:-}" ]; then reg=(-m "$OO_CERT_EMAIL"); else reg=(--register-unsafely-without-email); fi
  # Standalone, on port 80, before nginx holds it; renewals later go through
  # nginx's webroot (the certbot service).
  "${DOCKER[@]}" compose stop nginx >/dev/null 2>&1 || true
  "${DOCKER[@]}" compose run --rm -p 80:80 --entrypoint certbot certbot certonly --standalone \
    -d "$OO_DOMAIN" --agree-tos -n "${reg[@]}"
fi

step "Start"
"${DOCKER[@]}" compose up -d 2>&1 | tail -4
HTTPS_PORT="${OO_HTTPS_PORT:-443}"
for _ in $(seq 1 60); do
  if curl -fsk -o /dev/null --max-time 5 --resolve "$OO_DOMAIN:$HTTPS_PORT:127.0.0.1" "https://$OO_DOMAIN:$HTTPS_PORT/healthz"; then
    echo "  https://$OO_DOMAIN/healthz answers"
    cat <<EOF

Done. Sign in at https://$OO_DOMAIN as $OO_ROOT_EMAIL; the password is OO_ROOT_PASSWORD in .env.
Next, from your laptop, for each company:
  OO_URL=https://$OO_DOMAIN OO_ROOT_EMAIL=$OO_ROOT_EMAIL OO_ROOT_PASSWORD=... monitoring/new-company.sh <company>
EOF
    exit 0
  fi
  sleep 3
done
"${DOCKER[@]}" compose ps
die "https://$OO_DOMAIN/healthz did not answer in 3 minutes; see: docker compose logs openobserve nginx"
