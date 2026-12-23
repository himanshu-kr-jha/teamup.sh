# Writing mail: the routes (stage 4)

The shapes the composer, the e2e spec and the Go tests share.
All routes are under `/api/mail`, behind the session, and answer 404 for a mailbox the caller may not open, as stage 3's do.
Errors are `{"error": "<sentence>"}`; a refusal the screens show as is has status 400 (or 403 for a From the person may not use, 413 for attachments over the limit, 429 for the daily cap).

## Shared shapes

```ts
type Person = { name: string; address: string };            // as stage 3
type Attached = { blobId: string; name: string; type: string; size: number };
type DriveLink = { id: string; name: string; url: string };  // url is <BaseURL>/drive/f/<id>

type DraftBody = {
  from?: string;            // an address the person may send as; default their main address
  to: string[];             // "asha@x.test" or "Asha Patel <asha@x.test>"
  cc: string[];
  bcc: string[];
  subject: string;
  html: string;             // the composer's HTML; cleaned to bold, italic, lists, links, quote
  inReplyTo?: string;       // the JMAP id of the message replied to (sets In-Reply-To and References)
  forwardOf?: string;       // the JMAP id of the message forwarded (kept for the record)
  attachments: Attached[];  // from an upload, from Drive, or a forwarded original's
  driveLinks: string[];     // Drive item ids, added below the body as links
};

type Draft = DraftBody & {
  id: string;               // the draft's JMAP id; it CHANGES on every PUT (mail is immutable), use the new one
  threadId: string;
  savedAt: string;          // ISO time
  to: string[]; cc: string[]; bcc: string[];
  driveLinks: string[];
  links: DriveLink[];       // the Drive links resolved, for chips
  outsideRecipients: boolean; // a Drive link is added and a recipient is outside the organization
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
| `POST /boxes/:box/uploads` | multipart, one part `file` | 201 `Attached` |
| `POST /boxes/:box/uploads/drive` | `{itemId}` | 201 `Attached` (Attach from Drive copies the bytes) |
| `GET /contacts` | `?q=as` | `{contacts: [{name, address, member}]}`: members first, then recent addresses |
| `GET /signature` | | `{signature}` (plain text) |
| `PUT /signature` | `{signature}` | `{signature}` |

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

Sending checks, in this order:

1. `From` the person may not send as: 403 "You cannot send from <address>." (also refused on saving a draft).
2. No recipient: "Add at least one recipient."
3. A bad address: "ravi@example is not a complete address."
4. More than 100: "A message can go to at most 100 people."
5. Attachments over the limit: 413 "Attachments can be 25 MB in all. Send report.mp4 as a Drive link instead." (the largest attachment is named; the answer also carries `{"attachment": "report.mp4"}`).
6. The daily cap: 429 "You have sent 500 messages today, the most allowed. You can send again from 14:20." (the time in the sender's time zone).

An upload whose bytes are not what its name says: 400 "report.pdf is not really a PDF document, so it was not added."
An upload over the attachment limit: 413 with the attachments sentence naming it.

The composer shows "People outside your organization cannot open Drive links." when `outsideRecipients` is true (it can also work it out from `orgDomains` before saving).
