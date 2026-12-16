# 11 — Message search

**What to build:** The search box in the header finds messages.

It is decorative today, and the endpoint the frontend expects does not exist on the server — this is unbuilt, not merely unwired. The groundwork is already in place: the messages table carries a generated full-text column with a GIN index, and the platform spec settled the query approach (Google-style parsing, relevance ranking, highlighted snippets).

**Blocked by:** None — can start immediately.

**Status:** ready-for-agent

- [ ] Typing a query returns matching messages, best match first
- [ ] Results show the channel, the author, when it was sent, and a snippet with the match highlighted
- [ ] Quoted phrases and negated terms behave the way a search box is expected to
- [ ] A result links through to that message in its channel
- [ ] Results can be narrowed to a channel, a person, or a date range
- [ ] Results only ever include channels the searcher can read, and never another organization's messages
- [ ] Results are paged rather than returning everything
- [ ] No matches shows an empty state; a failure says so

## Comments

2026-12-13, audit: partly done.
The endpoint exists (GET /search/messages, internal/chat/routes.go:52-91; SearchMessages internal/chat/chat.go:2512) using websearch_to_tsquery for quotes and negation, ts_rank_cd ranking and ts_headline snippets, with channel, author, limit and offset parameters.
The header box (web/src/features/search/SearchBox.tsx) shows channel, author, time and the highlighted snippet, plus matching files, and an empty state.
Tests: internal/chat/search_test.go TestSearchFindsMatchingMessages, TestSearchOnlyReturnsReadableChannels, TestSearchNeverCrossesOrganizations, TestSearchCanBeNarrowedToAChannelAndAuthor, TestSearchIsPaged, TestSearchHighlightDoesNotEmitHTML, TestAnExactMatchOutranksAnApproximateOne.
Still missing: a result opens its channel (SearchBox.tsx:204, navigate(`/chat/${r.channelId}`)), not the message itself.
There is no date-range filter in the API, and the UI offers no way to narrow by channel or person.
The UI shows only the first page of results, with no way to load more.
A failed search shows nothing rather than saying it failed.

2026-12-13, spec: Criteria in .scratch/product-gaps-dec/spec.md section 1.
