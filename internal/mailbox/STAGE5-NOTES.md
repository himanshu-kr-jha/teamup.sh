# Stage 5: who owns what in the backend

Working notes for the stage 5 builders; removed when stage 5 is merged.

## Route wiring

- `RegisterRoutes` in `internal/mailbox/routes.go` keeps one admin group (`/mail/admin`, with `installed` and `manager`).
- The shared inbox routes are mounted by `h.sharedRoutes(admin)` (file `shared_routes.go`, the lead's).
- Aliases and team addresses: put `func (h *handler) listRoutes(admin *gin.RouterGroup)` in a file of your own (for example `lists_routes.go`) and add the one line `h.listRoutes(admin)` right after `h.sharedRoutes(admin)` in `RegisterRoutes`; the lead resolves that line when merging.
- `cmd/teamup/main.go` is the lead's: say in your branch's last commit message (or in this file) what must be wired there (the `internal/org` hook for team membership, the hourly recompute), and the lead wires it.

## Audit

- Use `audit.Write(ctx, tx, audit.Entry{...})` inside the same transaction, as `addresses.go` does; no new helper.
- Actions: `mail.shared_made`, `mail.shared_grants_changed` (lead), `mail.alias_changed`, `mail.team_address_changed` (lists).

## Shared code the lead adds

- `mailbox.Open` and `mailbox.Openable` take shared inboxes into account; `Opened` gains `Role` ("" for one's own, "read" or "reply") and `Watching`.
- `Delivered` gains `Watchers`: who is told by a notification (the owner of a personal mailbox; the watchers who still have access to a shared inbox); `Readers` is everybody who gets `mail.changed`.
- A new address for a shared inbox goes through the same `holderOf` and `clash` as a person's address.
