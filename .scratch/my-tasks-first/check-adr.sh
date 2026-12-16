#!/usr/bin/env bash
# Criterion 3 of .scratch/my-tasks-first/spec.md: the ADR that records the
# owner's decision that every member may list and open every task.
# Run from the repository root:  .scratch/my-tasks-first/check-adr.sh
set -u
adr=docs/adr/0002-every-member-reads-every-task.md
fail=0
need() {
  if ! grep -qiE -- "$1" "$adr"; then
    echo "missing in $adr: $2"
    fail=1
  fi
}
if [ ! -f "$adr" ]; then
  echo "missing: $adr"
  exit 1
fi
need 'every member' 'that every member may list and open every task'
need '(list|see).*(open|read)|(open|read).*(list|see)' 'that it covers both listing and opening'
need '2026-12-13|13 December 2026' 'the date of the owner decision'
need 'GET /tasks/dashboard|tasks/dashboard' 'that the dashboard own-work rule is about GET /tasks/dashboard'
need 'task-dashboard/spec\.md' 'a reference to .scratch/task-dashboard/spec.md'
need 'ticket 33|33-all-tasks-tab' 'that ticket 33 is resolved by it'
if grep -q $'\xe2\x80\x94' "$adr"; then
  echo "$adr uses the em dash; use - instead"
  fail=1
fi
[ "$fail" = 0 ] && echo "ADR check passed"
exit "$fail"
