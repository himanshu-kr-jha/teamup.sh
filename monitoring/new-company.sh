#!/usr/bin/env bash
#
# Adds a company to the monitoring server, or brings one up to date, from your
# laptop: its own OpenObserve organization, an ingest account only for it, the
# dashboards (monitoring/dashboards) and the alerts (monitoring/alerts) with
# where they are sent. It ends by printing the lines for that company's TeamUp
# server .env (docs/MONITORING.md, "Adding a company").
#
#   OO_URL=https://monitor.example.com OO_ROOT_EMAIL=ops@example.com \
#     monitoring/new-company.sh acme --feed-url https://teamup.acme.com/api/hooks/... \
#       --email ops@example.com
#
# Options:
#   --feed-url URL        a TeamUp feed's address (channel settings, Feeds, New feed,
#                         "Anyone with the address"): alerts post there as cards
#   --feed-header 'H: v'  if that feed asks for a header, the header and its secret
#   --email a@b,c@d       also send alerts by email (needs SMTP on the server);
#                         OpenObserve mails only its own users, so each address
#                         is added to the organization (it cannot sign in)
#   --logs off            metrics and health only: print TEAMUP_MONITOR_LOGS=off
#   --redact on           take emails and IP addresses out of log lines
#   --rotate-token        make a new ingest token; the old one stops working
#   --insecure            accept self-signed certificates, on the monitoring
#                         server and on the feed (a trial setup only)
#
# Safe to run again: the organization, destinations, dashboards and alerts are
# updated in place. The ingest token is shown only when it is made, so a second
# run without --rotate-token prints the .env lines without it.
#
# The administrator password is read from OO_ROOT_PASSWORD, or asked for
# (hidden). It never goes on a command line.
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"

die() { echo "new-company: $*" >&2; exit 1; }
COMPANY="" FEED_URL="" FEED_HEADER="" EMAILS="" LOGS=on REDACT=off ROTATE=0 INSECURE=0
while [ $# -gt 0 ]; do
  case "$1" in
    --feed-url) FEED_URL="$2"; shift 2 ;;
    --feed-header) FEED_HEADER="$2"; shift 2 ;;
    --email) EMAILS="$2"; shift 2 ;;
    --logs) LOGS="$2"; shift 2 ;;
    --redact) REDACT="$2"; shift 2 ;;
    --rotate-token) ROTATE=1; shift ;;
    --insecure) INSECURE=1; shift ;;
    -h|--help) awk 'NR==1{next} /^#/{sub(/^#[[:space:]]?/,""); print; next} {exit}' "$0"; exit 0 ;;
    -*) die "unknown option: $1 (try --help)" ;;
    *) [ -z "$COMPANY" ] || die "one company at a time"; COMPANY="$1"; shift ;;
  esac
done
[ -n "$COMPANY" ] || die "name the company: monitoring/new-company.sh <company> (try --help)"
case "$COMPANY" in *[!a-z0-9-]*|-*) die "the company is a short name of a-z, 0-9 and -, such as acme" ;; esac
case "$LOGS" in on|off) ;; *) die "--logs is on or off" ;; esac
case "$REDACT" in on|off) ;; *) die "--redact is on or off" ;; esac
[ -n "${OO_URL:-}" ] || die "set OO_URL to the monitoring server, such as https://monitor.example.com"
[ -n "${OO_ROOT_EMAIL:-}" ] || die "set OO_ROOT_EMAIL to its administrator"
if [ -z "${OO_ROOT_PASSWORD:-}" ]; then
  read -rsp "OpenObserve password for $OO_ROOT_EMAIL: " OO_ROOT_PASSWORD; echo
fi
export OO_URL OO_ROOT_EMAIL OO_ROOT_PASSWORD COMPANY FEED_URL FEED_HEADER EMAILS LOGS REDACT ROTATE INSECURE HERE

exec python3 - <<'PY'
import base64, glob, json, os, secrets, ssl, sys, urllib.error, urllib.parse, urllib.request

e = os.environ
base = e["OO_URL"].rstrip("/")
company = e["COMPANY"]
auth = "Basic " + base64.b64encode(f'{e["OO_ROOT_EMAIL"]}:{e["OO_ROOT_PASSWORD"]}'.encode()).decode()
ctx = ssl.create_default_context()
if e["INSECURE"] == "1":
    ctx.check_hostname = False
    ctx.verify_mode = ssl.CERT_NONE

def api(method, path, body=None, ok=(200, 201)):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(base + path, data=data, method=method,
                                 headers={"Authorization": auth, "Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, context=ctx, timeout=60) as r:
            raw = r.read()
            return r.status, (json.loads(raw) if raw.strip() else None)
    except urllib.error.HTTPError as err:
        raw = err.read().decode(errors="replace")
        if err.code in ok:
            return err.code, None
        return err.code, raw

def must(method, path, body=None):
    code, out = api(method, path, body)
    if code not in (200, 201):
        sys.exit(f"new-company: {method} {path} answered {code}: {str(out)[:400]}")
    return out

def step(text):
    print(f"\n== {text}")

# ── the organization ─────────────────────────────────────────────────────────
step(f"Organization {company}")
orgs = must("GET", "/api/organizations")["data"]
org = next((o["identifier"] for o in orgs if o["name"] == company), None)
if org:
    print(f"  already there: {org}")
else:
    org = must("POST", "/api/organizations", {"name": company})["identifier"]
    print(f"  made: {org}")
O = f"/api/{org}"

# ── the ingest account: this organization and nothing else ──────────────────
step("Ingest account")
account = f"collector-{company}@teamup.monitoring"
accounts = must("GET", f"{O}/service_accounts")["data"]
token = None
if any(a["email"] == account for a in accounts) and e["ROTATE"] == "1":
    must("DELETE", f"{O}/service_accounts/{urllib.parse.quote(account)}")
    accounts = []
if any(a["email"] == account for a in accounts):
    print(f"  already there: {account} (its token was shown when it was made; --rotate-token makes a new one)")
else:
    token = must("POST", f"{O}/service_accounts", {"email": account, "first_name": "Collector", "last_name": company})["token"]
    print(f"  made: {account}")

# ── where alerts go ──────────────────────────────────────────────────────────
step("Alert destinations")
def template(name, body, kind="http", title=""):
    t = {"name": name, "body": body, "type": kind, "title": title, "isPrebuilt": False}
    code, _ = api("GET", f"{O}/alerts/templates/{name}")
    if code == 200:
        must("PUT", f"{O}/alerts/templates/{name}", t)
    else:
        must("POST", f"{O}/alerts/templates", t)

def destination(d):
    code, _ = api("GET", f"{O}/alerts/destinations/{d['name']}")
    if code == 200:
        must("PUT", f"{O}/alerts/destinations/{d['name']}", d)
    else:
        must("POST", f"{O}/alerts/destinations", d)
    print(f"  {d['name']}")

templates = json.load(open(os.path.join(e["HERE"], "alerts", "templates.json")))
destinations = []
recovery = []
if e["FEED_URL"]:
    headers = {}
    if e["FEED_HEADER"]:
        k, _, v = e["FEED_HEADER"].partition(":")
        headers[k.strip()] = v.strip()
    for name in ("teamup-feed-firing", "teamup-feed-recovered"):
        t = templates[name]
        template(name, json.dumps(t["body"], indent=2).replace('"__COMPANY__"', json.dumps(company)))
        destination({"name": name, "type": "http", "url": e["FEED_URL"], "method": "post",
                     "skip_tls_verify": e["INSECURE"] == "1", "headers": headers, "template": name})
    destinations.append("teamup-feed-firing")
    recovery.append("teamup-feed-recovered")
if e["EMAILS"]:
    # OpenObserve mails only people of the organization. The free edition has
    # one role, admin, so each address is added as one, with a long random
    # password nobody is shown: it receives alerts but cannot sign in until the
    # administrator gives it a password (IAM, Users).
    members = {u["email"] for u in must("GET", f"{O}/users")["data"]}
    for addr in [x.strip() for x in e["EMAILS"].split(",") if x.strip()]:
        if addr not in members:
            must("POST", f"{O}/users", {"email": addr, "first_name": "Alerts", "last_name": company,
                                         "password": secrets.token_urlsafe(24) + "-A1", "role": "admin"})
            print(f"  {addr}: added to the organization, to be mailed")
    t = templates["email"]
    template("email", t["body"].replace("__COMPANY__", company), kind="email", title=t["title"].replace("__COMPANY__", company))
    destination({"name": "email", "type": "email", "emails": [x.strip() for x in e["EMAILS"].split(",") if x.strip()],
                 "template": "email"})
    destinations.append("email")
    recovery.append("email")
if not destinations:
    print("  none: give --feed-url and/or --email, or the alerts are made but tell nobody")

# ── dashboards ───────────────────────────────────────────────────────────────
step("Dashboards")
existing = must("GET", f"{O}/dashboards")
listed = existing.get("dashboards", existing.get("list", [])) if isinstance(existing, dict) else []
for path in sorted(glob.glob(os.path.join(e["HERE"], "dashboards", "*.json"))):
    d = json.load(open(path))
    for old in listed:
        if old.get("title") == d["title"]:
            api("DELETE", f"{O}/dashboards/{old.get('dashboard_id') or old.get('dashboardId')}")
    must("POST", f"{O}/dashboards", d)
    print(f"  {d['title']}")

# ── alerts ───────────────────────────────────────────────────────────────────
step("Alerts")
code, current = api("GET", f"/api/v2/{org}/alerts?page_size=1000")
current = (current or {}).get("list", []) if code == 200 and isinstance(current, dict) else []
for path in sorted(glob.glob(os.path.join(e["HERE"], "alerts", "[0-9]*.json"))):
    a = json.load(open(path))
    a["destinations"] = destinations
    a["recovery_destinations"] = recovery
    a["notify_on_recovery"] = bool(recovery)
    a["enabled"] = True
    for old in current:
        if old.get("name") == a["name"]:
            api("DELETE", f"/api/v2/{org}/alerts/{old.get('alert_id') or old.get('id')}")
    must("POST", f"/api/v2/{org}/alerts", a)
    print(f"  {a['name']}")

# ── what the company's server needs ─────────────────────────────────────────
print(f"""
Done. Add these lines to the .env of {company}'s TeamUp server, then deploy
(make deploy, or on the server: docker compose --profile monitoring up -d):
""")
print(f"TEAMUP_MONITOR_URL={base}")
print(f"TEAMUP_MONITOR_ORG={org}")
print(f"TEAMUP_MONITOR_USER={account}")
print(f"TEAMUP_MONITOR_TOKEN={token if token else '<unchanged: keep the one you have, or run again with --rotate-token>'}")
print(f"TEAMUP_MONITOR_COMPANY={company}")
if e["LOGS"] == "off":
    print("TEAMUP_MONITOR_LOGS=off")
if e["REDACT"] == "on":
    print("TEAMUP_MONITOR_REDACT=on")
if e["INSECURE"] == "1":
    print("TEAMUP_MONITOR_TLS_VERIFY=false")
print(f"\nDashboards: {base}/web/dashboards?org_identifier={org}")
PY
