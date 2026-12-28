# Mail fixtures for stages 3 and 4

Messages from outside for the reading tests; deliver them with `mailtest.DeliverEML`, which replaces the From and To headers so one fixture serves any test mailbox.

- `html-dangerous.eml` serves MR-5: HTML with a script, an `onerror` attribute, a form, a `javascript:` link, an outside picture and a `cid:` inline PNG.
- `png-real.eml` serves MR-6: an attachment `photo.png` whose bytes are a real PNG, served in place.
- `png-fake.eml` serves MR-6: an attachment `photo.png` whose bytes are plain text, served as a download.
- `html-attachment.eml` serves MR-6: a `page.html` attachment, which always downloads.
- `thread-1.eml` serves MR-4: the first message of a conversation.
- `thread-2.eml` serves MR-4: the reply from an outside address, the second message in date order.
- `thread-3.eml` serves MR-4: the last reply, with References to both earlier messages.
- `body-word.eml` serves MR-8: a plain message whose body holds the unusual word `zanzibarquokka`.
- `with-attachment.eml` serves MR-8: a message with a real PDF attachment, found by `has:attachment`.
- `reply-source.eml` serves the stage 4 reply and forward tests (MW-2, MW-3): a message from outside with a fixed Message-ID and one small valid PDF attachment, `survey.pdf`.
- `long-body.eml` serves the stage 6 share test (MI-3): a plain message of about 500 characters, so the card's excerpt has to be cut.
- `teamup-request.ics` serves the invitations-list-everyone test: a TeamUp meeting's invitation as TeamUp writes it, naming the organizer (accepted), a member, three guests with answers of their own, and the reader (`asha@teamup.test`) as the fourth attendee.
