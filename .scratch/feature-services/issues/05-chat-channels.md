# 05 — Chat channels

**What to build:** A user can create a channel, see the organization's channels in the sidebar, open one, and add someone to it.

The chat screen currently renders a hardcoded "Current Channel" placeholder because listing, creating and fetching channels all return nothing. This slice replaces the placeholder with real data and is the foundation the message history slice builds on.

**Blocked by:** 01 — Shared database test harness.

**Status:** resolved

- [ ] Creating a channel from the UI persists it and it appears in the sidebar without a manual refresh
- [ ] The sidebar lists the channels the signed-in user can see, and an organization with no channels shows an empty state rather than a placeholder channel
- [ ] Opening a channel shows its real name, type and description
- [ ] A member can be added to a channel and then sees that channel in their own sidebar
- [ ] Direct-message, group and public channel types are all creatable and are distinguished in the list
- [ ] Channels are scoped to the caller's organization; a channel id from another organization is not readable
- [ ] Requesting a channel that does not exist reports not-found rather than an empty channel

## Comments

2026-12-13, audit: done.
ListChannels, CreateChannel, GetChannel and AddMember are implemented (internal/chat/chat.go:801, 875, 952, 1212) and routed in internal/chat/routes.go:28-38.
The sidebar lists real channels and opens a new one after creation (web/src/features/chat/CreateChannelDialog.tsx, onCreated after invalidating ['channels']); direct messages come from NewDirectMessageDialog.tsx via POST /channels/direct.
Private, public and announcement channels and DMs are distinguished in the list (DMs show the other person's avatar and presence, ChatPage.tsx:1080-1090).
Tests in internal/chat/chat_test.go: TestCreateChannelMakesTheCreatorAnOwner, TestListChannelsShowsOnlyWhatTheUserCanSee, TestListChannelsIsEmptyForAFreshOrganization, TestGetChannelDoesNotCrossOrganizations, TestAddMemberIsIdempotentAndScoped, TestAPrivateChannelStillRefusesOutsiders, TestOpeningAConversationTwiceReturnsTheSameOne.
