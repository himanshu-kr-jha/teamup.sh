# 02 — Close the file access-control hole

**What to build:** File upload and download URLs that only work for files the caller is actually entitled to.

The two access checks behind the file endpoints currently accept everything unconditionally. Any authenticated user can therefore ask for a presigned upload URL under any organization's prefix, or a presigned download URL for any object key they can name — including another organization's chat attachments, task attachments and call recordings. Presigned URLs bypass the application once issued, so this is a live data-exposure bug rather than a missing feature.

This is listed as security work, not a feature slice: it makes an existing, reachable endpoint safe.

**Blocked by:** 01 — Shared database test harness.

**Status:** ready-for-agent

- [ ] An upload URL is only issued when the caller's organization matches the organization the object will be stored under
- [ ] An upload URL is only issued when the caller may write to the referenced parent (the channel, task or call the attachment belongs to)
- [ ] A download URL is only issued when the object key belongs to the caller's organization and the caller may read its parent
- [ ] A request naming another organization's object key is refused, and the refusal does not reveal whether that object exists
- [ ] Attempts are logged with enough context to investigate, without logging the presigned URL itself
- [ ] Tests cover: same-org allowed, cross-org refused, unknown object refused, and a caller without access to the parent refused

## Comments

2026-12-13, audit: partly done.
The hole is closed: validateAccess (internal/files/files.go:463) checks organization membership and parent access before an upload URL is issued, and validateObjectAccess (files.go:489) re-derives the organization and parent from the object key before a download URL is issued.
parseObjectKey (files.go:513) refuses other organizations, traversal and malformed keys with one uniform "access denied", so a refusal does not reveal whether the object exists.
requireParentAccess (files.go:556) checks channel membership for chat files and organization ownership for tasks and recordings; avatars and exports are limited to the uploader.
Tests: internal/files/access_test.go covers same-org allowed (TestDownloadIsAllowedForOwnOrganizationObject, TestUploadIsAllowedForAChannelMember), cross-org refused (TestUploadIsRefusedForAnotherOrganization, TestDownloadIsRefusedForAnotherOrganizationsObject), traversal and malformed keys, and a non-member of the parent refused (TestUploadIsRefusedWithoutAccessToTheParent, TestDownloadIsRefusedForANonMemberOfTheParentChannel).
Still missing: refused attempts are not logged with enough context to investigate.
The only trace is the generic access log line in internal/observability/observability.go:207-213 (method, path without query, status, IP), which carries neither the user, the organization nor the object key.
A warning log in GetUploadURL / GetDownloadURL (internal/files/routes.go:305, 350) on a forbidden result, with user, org and key but not the URL, would close this.

2026-12-13, spec: Criteria in .scratch/product-gaps-dec/spec.md section 7.
