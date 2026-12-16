# QA report: my tasks first on the board

Verdict: PASS

Date: 2026-12-15.
Branch head tested: dd3e15a, plus the one-line test fix described in `qa-notes.md`.

## Results

- 30 criteria, 30 green, 0 red, 0 manual.
  See `test-matrix.md` (column "Now") for the test behind each one.
- Test integrity: no assertion weakened, skipped or deleted.
  The only changes to the acceptance tests are the label-id fix in `dashboard.y-minefirst.spec.ts` (the original seeded a label by name where the API takes ids, so it could never pass; agreed) and the builder's `?tab=overview` and Board-fallback edits in four older specs, which criterion 25 allows.
- Go `./internal/tasks/` all green.
  Vitest `src/features/tasks` 106/106.
  New e2e spec 17/17, and 39/39 with `--repeat-each=3`.
  Regression batch (dashboard, blockedon, mytasks, fixes, search, tasknews, tasklong, ux, shortcuts, responsive, meetings section 8) all green.
- Coverage: each criterion is proven by an assertion on the behaviour (server reasons, order, divider, computed stripe and tint, WCAG ratios, URL and remembered scope, drag, phone no-overflow), not by a tautology.
- Production diff read: org scoping is unchanged (the viewer's reasons are computed only for tasks already filtered by organization, no new endpoint), no new SQL injection surface (the viewer id is a bound parameter), one extra statement per page, no em dashes.

## Screenshots (desktop 1280 and phone 375, light and dark, All, Team, My tasks, Overview, list layout)

`.scratch/my-tasks-first/screens/`.
Best ones: `all-desktop-light.png`, `all-desktop-dark.png`, `all-phone-dark.png`, `team-phone-light.png`, `all-list-desktop-light.png`.
Nothing overflows sideways, chips wrap inside the card, the stripe, chip and divider read clearly in both themes, titles line up.

## Findings (none blocks the merge)

1. low, web/src/features/tasks/BoardView.tsx:128 - picking a scope adds a history entry (`setParams` without `replace`), so the Back button steps through every scope the person clicked before leaving the Tasks page.
   Suggest `setParams(..., { replace: true })`.
2. low, web/src/features/tasks/BoardView.tsx:126 - until the dashboard scope is known, `?scope=team` is taken at its word for anybody, so an employee opening such a link briefly sees the Team tasks tab and sends a `scope=team` request before it flips to All tasks.
3. nit (visual), light mode: the 4% tint is almost invisible against the lavender column; the stripe and chip carry the signal, which is what the spec intends, so no change needed unless the owner wants a stronger tint.
4. nit (visual), web/src/features/tasks/BoardView.tsx:628 - the "Everyone else" divider has only `pt-1` above it, so it sits a little closer to the card above than to the one below.
