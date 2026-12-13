# 02 — Create a channel from the UI

**What to build:** The "New Channel" button in the chat sidebar actually creates a channel.

The button exists and does nothing — its click handler is empty. Everything behind it is implemented and tested: creating a channel makes the creator its owner, and the new channel appears in the sidebar for anyone entitled to see it.

**Blocked by:** 01 — Dialog and form primitives.

**Status:** ready-for-agent

- [ ] "New Channel" opens a form asking for a name, a type and an optional description
- [ ] Creating a channel adds it to the sidebar without a manual refresh, and opens it
- [ ] The creator can administer the channel immediately
- [ ] A public channel is visible to the whole organization; a private one only to its members
- [ ] A duplicate or invalid name is reported in the form rather than silently failing
- [ ] Cancelling closes the dialog and creates nothing

## Comments

2026-12-13, audit: partly done.
"New channel" opens web/src/features/chat/CreateChannelDialog.tsx with name, visibility (private, public, and announcement for channel admins) and an optional description, and can add members to a private channel.
On success it invalidates ['channels'] and opens the new channel (onCreated), and cancelling creates nothing.
The creator is the owner (TestCreateChannelMakesTheCreatorAnOwner), and visibility is tested (TestListChannelsShowsOnlyWhatTheUserCanSee, TestAPrivateChannelStillRefusesOutsiders, TestAnOrgWideChannelEnrolsEverybodyWhenItIsCreated in internal/chat/chat_test.go).
Still missing: the server does not validate the name.
CreateChannel (internal/chat/routes.go:231-270, internal/chat/chat.go:875) accepts a duplicate name, an over-long name, and, through the API, no name at all for a group or public channel; only the dialog's "Give the channel a name" check stops an empty one.
So a duplicate or invalid name is never reported in the form.

2026-12-13, spec: Criteria in .scratch/product-gaps-dec/spec.md section 2.
