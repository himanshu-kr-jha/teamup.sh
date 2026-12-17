# 01 — Dialog and form primitives, with errors the user can see

**What to build:** A reusable modal-with-form building block, and one consistent way for a failed request to become something the user actually sees.

Two things force this first. There is no dialog component at all, even though the Radix dialog dependency is already installed, and four of the tickets below each need one to create something. And a failed request currently disappears: the Settings save writes the error to the browser console and leaves the button looking like it worked, so a broken action is indistinguishable from a successful one.

**Blocked by:** None — can start immediately.

**Status:** ready-for-agent

- [ ] A dialog primitive exists, closes on escape and on backdrop click, traps focus while open, and returns focus to whatever opened it
- [ ] A form inside a dialog can report per-field validation errors and a form-level failure without closing
- [ ] Submitting shows a pending state and cannot be double-submitted
- [ ] A failed API call surfaces a readable message to the user rather than only the console
- [ ] The message distinguishes "you did something wrong" from "something broke", following the status the API returns
- [ ] The existing Settings save is migrated onto it as the first caller, so the pattern is proven by a real screen

## Comments

2026-12-13, audit: partly done.
The dialog primitive is web/src/shared/components/FormDialog.tsx on the Radix dialog (web/src/shared/components/ui/dialog), which gives escape, backdrop close, focus trap and focus return.
It shows a pending spinner, guards double submit (line 58) and keeps the dialog open with a form-level error on failure (lines 60-70, 88-96); it is used by every create dialog (channels, tasks, calls, teams and more).
Failed requests become readable text through apiErrorMessage (web/src/shared/api/errors.ts), which shows the API's message for a 4xx and a fallback for a 5xx or no response.
The Settings save uses it (web/src/features/settings/SettingsPage.tsx:61-75, a toast on success and on failure).
Still missing: per-field validation errors.
apiFieldErrors in errors.ts is never called, no API response carries a `fields` object, and FormDialog has only one form-level error slot.
Forms rely on disabling submit with a reason (disabledReason) instead.

2026-12-13, spec: Criteria in .scratch/product-gaps-dec/spec.md section 2.
