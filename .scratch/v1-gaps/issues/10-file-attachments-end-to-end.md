# 10 — File attachments end to end

**What to build:** Attaching a file to a message or a task keeps it: it shows up afterwards and can be downloaded again.

Uploading half-works today. Presigned upload and download URLs are issued and properly access-controlled, but **nothing ever records the attachment**, so once the browser forgets the object key the file is unreachable. History does not return attachments either, so they vanish on reload.

**Blocked by:** 01 — Dialog and form primitives.

**Status:** resolved

- [ ] Attaching a file to a message stores a record of it, and the attachment is still shown after a reload
- [ ] The same holds for a task attachment
- [ ] Attachments come back with message and task history, with filename, size and type
- [ ] An image attachment previews inline; anything else offers a download
- [ ] Downloading works for another member of the same channel or task
- [ ] Someone outside the organization cannot download it, even with the object key
- [ ] Upload progress is visible, and a failed upload is reported rather than leaving a silent gap
- [ ] An upload that fails part-way does not leave an attachment record pointing at a missing object

## Comments

2026-12-13, audit: done.
Uploads are recorded through POST /files/record (RecordAttachment, internal/files/files.go:659), and messages and task comments carry their attachments with filename, size and type.
Images preview inline (web/src/features/files/ImageLightbox.tsx, AttachmentChip.tsx), other files download, and download access follows the parent (internal/files/files.go:556).
Upload progress and failures are shown (web/src/features/files/useUpload.ts:145-161, 361-387).
An upload that never reached storage cannot be recorded, and abandoned uploads are swept.
Tests: internal/chat/chat_test.go TestAMessageCarriesTheFilesSentWithIt, TestAMessageCannotClaimSomebodyElsesUpload; internal/files/access_test.go TestRecordedAttachmentCanBeListedAndResolved, TestTaskAttachmentAccessFollowsTheTask, TestDownloadIsRefusedForAnotherOrganizationsObject; internal/files/presign_test.go TestRecordingAnObjectThatWasNeverUploadedIsRefused; internal/files/files_test.go TestTheSweepOnlyTakesOldUnsentUploads.
