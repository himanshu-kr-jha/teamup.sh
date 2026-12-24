#!/bin/sh
#
# Prints the curl config that signs a request to the files bucket, for
# `scripts/s3-curl-config.sh | curl -K - --aws-sigv4 ...`. The credentials go
# to curl on its stdin, never as an argument anybody could list.
#
# With FILES_ACCESS_KEY and FILES_SECRET_KEY set in the environment it prints
# that key. With neither, it asks the EC2 instance metadata service (IMDSv2)
# for the temporary credentials of the instance's IAM role and prints those
# with their session token, so no key has to live on the server. Half a key is
# refused.
set -eu

ACCESS="${FILES_ACCESS_KEY:-}" SECRET="${FILES_SECRET_KEY:-}"
if [ -n "$ACCESS" ] && [ -n "$SECRET" ]; then
  printf 'user = "%s:%s"\n' "$ACCESS" "$SECRET"
  exit 0
fi
if [ -n "$ACCESS" ] || [ -n "$SECRET" ]; then
  echo "FILES_ACCESS_KEY and FILES_SECRET_KEY go together: set both, or neither to use the instance's IAM role" >&2
  exit 2
fi

IMDS="${TEAMUP_IMDS_ENDPOINT:-http://169.254.169.254}"
fail() { echo "no files key in .env and no IAM role from the instance metadata service: $1" >&2; exit 2; }
TOKEN=$(curl -sS -f --max-time 5 -X PUT -H 'X-aws-ec2-metadata-token-ttl-seconds: 300' \
  "$IMDS/latest/api/token") || fail "no metadata token"
ROLE=$(curl -sS -f --max-time 5 -H "X-aws-ec2-metadata-token: $TOKEN" \
  "$IMDS/latest/meta-data/iam/security-credentials/" | head -n 1) || fail "no role attached to this instance"
[ -n "$ROLE" ] || fail "no role attached to this instance"
curl -sS -f --max-time 5 -H "X-aws-ec2-metadata-token: $TOKEN" \
  "$IMDS/latest/meta-data/iam/security-credentials/$ROLE" |
  python3 -c '
import json, sys
c = json.load(sys.stdin)
if c.get("Code", "Success") != "Success":
    sys.exit("the role gave no credentials: " + c.get("Code", ""))
print("user = \"%s:%s\"" % (c["AccessKeyId"], c["SecretAccessKey"]))
print("header = \"x-amz-security-token: %s\"" % c["Token"])
' || fail "the role's credentials could not be read"
