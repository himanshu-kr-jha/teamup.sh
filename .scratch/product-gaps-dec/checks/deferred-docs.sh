#!/usr/bin/env bash
# Acceptance check for product-gaps-dec section 8 (documentation only).
# Run from anywhere: .scratch/product-gaps-dec/checks/deferred-docs.sh
# Prints each failed check and exits non-zero if any failed.
set -uo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
cd "$ROOT" || exit 2

ADR=docs/adr/0003-two-factor-and-account-deletion-deferred.md
TICKET=.scratch/v1-gaps/issues/13-remove-controls-for-features-not-in-v1.md
failed=0
fail() { echo "FAIL: $*"; failed=1; }

# The "not built" section of a file: from its heading to the next heading of the same level.
section() { awk -v h="$2" 'index($0, h) == 1 {on=1; print; next} on && /^#{1,3} / {exit} on {print}' "$1"; }

# 8.1: the ADR exists and names both as deferred.
if [ ! -f "$ADR" ]; then
  fail "8.1 $ADR does not exist"
else
  grep -qi "two-factor" "$ADR" || fail "8.1 the ADR does not name two-factor authentication"
  grep -qi "account deletion" "$ADR" || fail "8.1 the ADR does not name account deletion"
  grep -qi "deferred\|not in v1" "$ADR" || fail "8.1 the ADR does not say it is deferred"
fi

# 8.1: README "Not built" and ARCHITECTURE "Not built at all" name both and link the ADR.
for pair in "README.md|### Not built" "docs/ARCHITECTURE.md|### Not built at all"; do
  file="${pair%%|*}"; heading="${pair#*|}"
  text="$(section "$file" "$heading" | tr "\n" " " | tr -s " ")"
  [ -n "$text" ] || { fail "8.1 $file has no '$heading' section"; continue; }
  grep -qi "two-factor" <<<"$text" || fail "8.1 $file '$heading' does not list two-factor sign-in"
  grep -qi "self-service account deletion" <<<"$text" || fail "8.1 $file '$heading' does not list self-service account deletion"
  grep -q "0003-two-factor-and-account-deletion-deferred.md" <<<"$text" || fail "8.1 $file '$heading' does not link the ADR"
  grep -qi "guest access beyond meetings" <<<"$text" || fail "8.1 $file '$heading' still says guest access without 'beyond meetings'"
done

# 8.2: the ADR says what is in place instead and what would bring each back, one sentence per line.
if [ -f "$ADR" ]; then
  grep -qi "password change\|change.*password" "$ADR" || fail "8.2 the ADR does not mention password change as in place"
  grep -qi "session" "$ADR" || fail "8.2 the ADR does not mention the session list and revocation"
  grep -qi "deactivat" "$ADR" || fail "8.2 the ADR does not mention deactivation"
  grep -qi "bring.*back\|would change\|revisit" "$ADR" || fail "8.2 the ADR does not say what would bring each back"
  # One sentence per line: no prose line holds a full stop followed by a space and a capital letter.
  if grep -vE '^\s*(\||```|#|-|\*|[0-9]+\.)' "$ADR" | grep -qE '\. [A-Z]'; then
    fail "8.2 the ADR has a line with more than one sentence"
  fi
  grep -q "—" "$ADR" && fail "8.2 the ADR uses the em dash"
fi

# 8.3: ticket 13's last checkbox is ticked, with a comment pointing at the ADR.
grep -qE '^- \[x\] Anything removed is recorded as deferred' "$TICKET" || fail "8.3 ticket 13's last checkbox is not ticked"
grep -q "0003-two-factor-and-account-deletion-deferred" "$TICKET" || fail "8.3 ticket 13 does not point at the ADR"

[ "$failed" = 0 ] && echo "ok: section 8 documentation checks pass"
exit "$failed"
