# PDFs open in the chat, and files download from the menu

Status: resolved
Severity: Low
Asked for by: the user, "pdf in web pdf opener inside the chat, and download option similar for image, and add download option in drop down for files".

## Comments

2026-11-08, orchestrator: decision 51.
`web/src/features/files/PdfViewer.tsx`, `download.ts`, `AttachmentChip.tsx`, and the message menu in `ChatPage.tsx`.
Also fixed: a small picture's thumbnail was smaller than its own button, and file sizes and icons on a chip were unreadable inside your own message's coloured bubble; the chat's Send buttons had no accessible name.
Verified end to end: a real two-page PDF is drawn (ink on the canvas), zooms, downloads under its own name from the viewer and the chip; a picture downloads from its button and from the message menu.
Not verified: on a real phone, or with a very large PDF.

2026-12-13, audit: done.
`web/src/features/files/PdfViewer.tsx` opens from the chip (`AttachmentChip.tsx:199`), `web/src/features/files/download.ts` saves under the file's own name, and the message menu has Download per file (`web/src/features/chat/ChatPage.tsx:2171` and `:2282-2284`).
Tests: `web/e2e/meetings.y-features.spec.ts:58` (a PDF read page by page and downloaded) and `:102` (files from the message menu, a picture from its own button).
Still unchecked, as before: a real phone and a very large PDF; neither is a gap in the code.
