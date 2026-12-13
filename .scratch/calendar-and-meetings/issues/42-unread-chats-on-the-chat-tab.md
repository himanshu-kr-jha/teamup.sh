# The Chat tab shows how many chats have something unread

Status: resolved
Severity: Low
Asked for by: the user, "if anyone messages it should show the badge containing the number of chats sent the message".

## Comments

2026-11-08, orchestrator: decision 52.
`web/src/features/chat/useUnreadChats.ts`, the sidebar and the bottom navigation.
Bug found by the end-to-end test and fixed: opening a conversation set its badge to zero, but a list read back from the server before it had stored the read marker brought the old count back, and nothing zeroed it again until the next message. The open conversation now stays at zero whenever the list says otherwise.
Verified end to end: three messages in one room and one in another count as 2, live on another page, on a phone along the bottom, and reading one leaves 1.

2026-12-13, audit: done.
`web/src/features/chat/useUnreadChats.ts` counts conversations, not messages, and is shown in `web/src/features/layout/Sidebar.tsx:33` and `BottomNav.tsx:29`.
The stale-list bug is handled: `ChatPage.tsx:788-793` marks the open conversation read whenever it shows as unread, and `markChannelRead` (`ChatPage.tsx:816-827`) zeroes its count in the cached list.
Tests: `web/src/features/chat/useUnreadChats.test.ts` and `web/e2e/meetings.y-features.spec.ts:126-127` ("the Chat tab counts the conversations with something new, live, wherever you are").
