# Mail stage 7: calendar invitations by mail, the routes and shapes

From `.scratch/mail/spec.md`, section 7, and `.scratch/mail/stage-7-test-contract.md`.
Everything here is behind the session, under `/api`.

## A message's invitation

`GET /api/mail/boxes/:box/threads/:thread` gives each message that carries a calendar (a `text/calendar` part, else an `.ics` attachment) an `invite`:

```json
{
  "id": "a980af91-f1d8-4550-9fd3-3c0118fd548a",
  "method": "REQUEST",
  "title": "Quarterly planning",
  "start": "2027-01-15T09:30:00Z",
  "end": "2027-01-15T10:30:00Z",
  "allDay": false,
  "timeZone": "Asia/Kolkata",
  "location": "Board room 4, Bengaluru",
  "link": "https://meet.google.com/abc-defg-hij",
  "repeats": true,
  "organizer": { "name": "Priya Sharma", "address": "priya.sharma@gmail.com" },
  "state": "invited",
  "canAnswer": true
}
```

- `id` is the invitation on the reader's calendar, the same as the calendar item's `inviteId`; it is left out when the invitation is on nobody's calendar (a shared inbox's message, a guest's `REPLY`).
- `method` is `REQUEST`, `CANCEL` or `REPLY`.
- `start` and `end` are instants (RFC 3339, UTC); for an event of whole days (`allDay`) they are dates, `YYYY-MM-DD`, and `end` is the day after the last.
- `timeZone` is the zone the organizer wrote the times in, an IANA name, or `""`.
- `link` is the first `http` or `https` address in the place or the description, when there is one.
- `state` is `invited`, `accepted`, `tentative`, `declined` or `cancelled`; on a `REPLY` it is what the guest answered.
- `stale` says a newer version of the invitation came since this message, and the card then shows the invitation as it now is; `updated` says this message changed an earlier version, and `answerCleared` that the new time cleared the answer given before.
- `unverified` says the engine could not vouch that the invitation is from its organizer, and `warning` says so in words ("We could not check that this invitation is from <organizer>."); such an invitation is on nobody's calendar and has no `id`.
- `repeatsUnsupported` says it repeats by a rule TeamUp does not repeat, so only its first time is on the calendar.
- `repliedBy` is, on a guest's `REPLY`, the guest who answered.
- `canAnswer` says Accept, Maybe and Decline may be pressed: only on the reader's own invitation, trusted, not cancelled, and not in Spam or Trash. The screens show no buttons at all when it is false or `id` is absent.
- A calendar part without a file name of its own is not listed in `attachments`; an `invite.ics` attachment still is.

## Answering

`POST /api/mail/invites/:id/answer` with `{"response": "accepted" | "tentative" | "declined"}` answers with the invitation in the shape above (`state` the new answer).

- The iMIP `REPLY` (`METHOD:REPLY`, the same `UID` and `SEQUENCE`, the organizer, and the person alone as `ATTENDEE` with `PARTSTAT=ACCEPTED`, `TENTATIVE` or `DECLINED`) goes to the organizer from the address the invitation was sent to (the mailbox's main address when it named none of the mailbox's addresses), through the address's identity, so it is DKIM-signed for the domain.
- Its subject is "Accepted: ", "Tentative: " or "Declined: " and the title; a copy is kept in Sent.
- It counts under the mailbox's daily cap like any message; at the cap it is refused with the cap's sentence (429) and nothing is recorded.
- 404 "That invitation was not found." for an invitation that is not the caller's; 409 "This event was cancelled, so there is nothing to answer." for a cancelled one; 400 "Answer accepted, tentative or declined." for any other word.

`GET /api/mail/invites/:id` is the caller's invitation in the same shape.

## The calendar

`GET /api/calendar` (and every read of somebody's calendar) has an item for each invitation by mail:

```json
{
  "id": "mail:a980af91-f1d8-4550-9fd3-3c0118fd548a",
  "kind": "busy",
  "source": "mail",
  "title": "Vendor contract review",
  "details": "Let us go through the vendor contract before we sign...",
  "startsAt": "2027-01-18T06:00:00Z",
  "endsAt": "2027-01-18T06:30:00Z",
  "inviteId": "a980af91-f1d8-4550-9fd3-3c0118fd548a",
  "inviteState": "Invited",
  "location": "Microsoft Teams Meeting",
  "link": "https://teams.microsoft.com/l/meetup-join/...",
  "organizerName": "Kumar, Ravi",
  "organizer": "ravi.kumar@contoso.com",
  "allDay": false
}
```

- `inviteState` is the contract's word: `Invited`, `Accepted`, `Maybe` or `Declined`.
- A repeating invitation has one item per occurrence in the range, each `id` `mail:<invite id>:<start in UTC>`.
- Only an accepted invitation takes the person's time: `GET /api/calendar/availability` and a meeting's conflicts leave the others out.
- A cancelled invitation has no item.
- An event of whole days has `allDay` true and runs from midnight to midnight on its person's own clock; the screens put it in the all-day row.

## Guests' answers

`GET /api/calls/:id/guest-link` gives each of `invites` a `response` (`accepted`, `declined` or `tentative`, left out while there is none) and `respondedAt`.
They are recorded when the guest's `REPLY` arrives in the organizer's mailbox: its `UID` is the one TeamUp gave the meeting (`<meeting id>@<TeamUp's host>`, the series' id for a recurring meeting), its `ORGANIZER` is the mailbox's own address, and the address it came from is the `ATTENDEE` it answers for and one invited to the meeting.

## Hide guest list

`GET /api/calls/:id/guest-link` also gives `hideGuestList`, false unless the organizer hid the list.
`PUT /api/calls/:id/guest-list` with `{"hidden": true}` hides it, `{"hidden": false}` shows it again, and answers the guest link; only the organizer or an administrator may (403 for another member of the meeting, 404 for anybody else).
For an occurrence of a recurring meeting it is the series' choice, carried on to the series that continues it.
Every guest's invitation names everybody taking part while it is false, and only the organizer and that guest while it is true; `GET /api/guest/:token` then leaves out `invited`, `invitedMore` and `guestsInvited`.
Hiding it sends every guest already emailed one quiet update (the same `UID`, `SEQUENCE` one higher); showing it sends nothing.
`PATCH /api/meetings/:id` takes `hideGuestList` too, saved in the edit's transaction before any guest is told of the edit.
A new start or end clears the guests' `response` and `respondedAt`; a guest's `REPLY` with a `RECURRENCE-ID` is not recorded.
