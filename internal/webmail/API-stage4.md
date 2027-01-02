# Writing mail: the routes (stage 4)

The shapes the composer, the e2e spec and the Go tests share.
All routes are under `/api/mail`, behind the session, and answer 404 for a mailbox the caller may not open, as stage 3's do.
Errors are `{"error": "<sentence>"}`.

## Shared shapes

```ts
type Person = { name: string; address: string };            // as stage 3
type Attached = { blobId: string; name: string; type: string; size: number };

type DraftBody = {
  from?: string;            // an address the person may send as; default their main address
  to: Array<string | Person>; // "Ravi Kumar <ravi@x.test>", "ravi@x.test" or {name, address}
  cc: Array<string | Person>;
  bcc: Array<string | Person>;
  subject: string;
  html: string;             // the composer's HTML; cleaned by the server's allow-list
  inReplyTo?: string;       // the JMAP id of the message replied to (sets In-Reply-To and References)
  forwardOf?: string;       // the JMAP id of the message forwarded (of this mailbox); its attachments go only as listed below
  attachments: Attached[];  // this mailbox's own blobs only; after every save take the answer's, as a draft's blobs go with it
  driveLinks: string[];     // Drive item ids, added below the body as links
};

type Draft = {
  id: string;               // the draft's JMAP id; it CHANGES on every PUT (mail is immutable): use the new one
  threadId: string;
  from: string;
  to: string[]; cc: string[]; bcc: string[]; // "Ravi Kumar <ravi@x.test>" or a bare address, as typed
  subject: string;
  html: string;             // without the block of Drive links, which `driveLinks` and `links` carry
  inReplyTo?: string;
  attachments: Attached[];
  driveLinks: string[];
  links: Array<{ id: string; name: string; url: string }>; // url is <BaseURL>/drive/f/<id>
  savedAt: string;
  outsideRecipients: boolean; // a Drive link is in it and a recipient is outside the organization
};
```

## Routes

| Route | Body | Answer |
| --- | --- | --- |
| `GET /boxes/:box/compose` | `?reply=<messageId>&mode=reply\|all\|forward`, or nothing for a new message | `ComposeStart` (below) |
| `POST /boxes/:box/drafts` | `DraftBody` | 201 `Draft` |
| `GET /boxes/:box/drafts/:id` | | `Draft` (open a draft from Drafts to continue it) |
| `PUT /boxes/:box/drafts/:id` | `DraftBody` | `Draft`, with a new `id` |
| `DELETE /boxes/:box/drafts/:id` | | 204 (Discard) |
| `POST /boxes/:box/drafts/:id/send` | none | `{id, threadId, sentAt}`: the message as it is in Sent |
| `POST /boxes/:box/drafts/:id/schedule` | `{sendAt}` (RFC 3339, ahead, at most 366 days) | 201 `Scheduled`: Send later; the draft stays in Drafts until the server sends it at that time through the send above. Scheduling it again moves the time |
| `GET /boxes/:box/scheduled` | | `{scheduled: Scheduled[]}`, soonest first |
| `DELETE /boxes/:box/scheduled/:id` | | 204: not sent, still in Drafts |
| `POST /boxes/:box/scheduled/:id/send` | none | as `drafts/:id/send`: Send now |
| `POST /boxes/:box/uploads` | multipart, one part `file` | 201 `Attached` |
| `POST /boxes/:box/uploads/drive` | `{itemId}` | 201 `Attached` (Attach from Drive copies the bytes) |
| `GET /contacts` | `?q=as` | `{contacts: [{name, address, member}]}`: members first, then recent addresses |
| `GET /signature`, `PUT /signature` | `{signature}` | `{signature}` (plain text) |
| `GET /prefs`, `PUT /prefs` | stage 3's, plus `signature` | the same signature, read and set with the other choices |

`Scheduled` is `{id, draftId, sendAt, subject, to: string[], failure, failedAt}`; `failure` says why a send at its time was refused for good (the draft is gone, the daily cap), and the event `mail.scheduled {boxId}` tells the person's pages that a scheduled message went or failed.
Scheduled messages live in `mail_scheduled` (migration 0121), so a restart loses none, and nothing is sent while Mail is off.

```ts
type ComposeStart = {
  from: string;               // the address to send from
  fromOptions: string[];      // every address the person may send as
  to: Person[]; cc: Person[];
  subject: string;            // "Re: ..." or "Fwd: ..." for replies and forwards
  html: string;               // an empty line, the signature, then for a reply or forward the quote
  inReplyTo?: string;         // set for reply and all
  forwardOf?: string;         // set for forward
  attachments: Attached[];    // a forward's original attachments
  signature: string;
  orgDomains: string[];       // the organization's mail domains: anything else is outside
  maxAttachmentBytes: number; // 26214400 by default
};
```

## Refusals, word for word

Sending checks, in this order, and submits nothing when one refuses:

1. A From the person may not send as: 403 "You cannot send from <address>." (also refused on saving a draft).
2. No recipient: 400 "Add at least one recipient."
3. A bad address: 400 "ravi@example is not a complete address."
4. More than 100: 400 "A message can go to at most 100 people."
5. Attachments over the limit: 413 "Attachments can be 25 MB in all. Send report.mp4 as a Drive link instead." (the largest attachment is named; the answer also carries `{"attachment": "report.mp4"}`).
6. The daily cap: 429 "You have sent 500 messages today, the most allowed. You can send again from 14:20." (the time in the sender's time zone).

An upload whose bytes are not what its name says: 422 "report.pdf is not really a PDF document, so it was not added." with `{"code": "FILE_MISMATCH", "filename"}`, as chat answers.
An upload over the attachment limit: 413 with the attachments sentence naming it.

The composer shows "People outside your organization cannot open Drive links." when `outsideRecipients` is true (it can also work it out from `orgDomains` before saving).
