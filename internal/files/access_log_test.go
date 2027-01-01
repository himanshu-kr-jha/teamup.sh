package files

// Acceptance tests for product-gaps-dec section 7: every refused file URL is
// logged once, at warn level, with who asked and for what. Written before the
// build, from the spec alone.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/testsupport"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// loggedService is the presigning service with its component logger writing
// JSON lines into a buffer the test reads.
func loggedService(t *testing.T) (*Service, *pgxpool.Pool, *bytes.Buffer) {
	t.Helper()
	svc, _, pool := multipartService(t)
	logs := &bytes.Buffer{}
	svc.SetLogger(zerolog.New(logs))
	return svc, pool, logs
}

// refusals are the file_access_refused lines in the log.
func refusals(t *testing.T, logs *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if line == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("a log line is not JSON: %q", line)
		}
		if entry["event"] == "file_access_refused" {
			out = append(out, entry)
		}
	}
	return out
}

func wantLine(t *testing.T, line map[string]any, want map[string]string) {
	t.Helper()
	if line["level"] != "warn" {
		t.Errorf("level: got %v, want warn", line["level"])
	}
	for k, v := range want {
		if got, _ := line[k].(string); got != v {
			t.Errorf("%s: got %v, want %q (line %v)", k, line[k], v, line)
		}
	}
}

func chatKey(orgID, channel string, name string) string {
	return "org-" + orgID + "/chat/" + channel + "/20260101T000000Z-" + name
}

// recorded gives a chat key the attachments row recording it, without which
// it is never handed out (.scratch/mail/spec.md, section 11, V-19).
func recorded(t *testing.T, pool *pgxpool.Pool, org *testsupport.Org, channel uuid.UUID, key string) string {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO attachments (org_id, uploaded_by, category, ref_id, object_key, filename, content_type, size_bytes)
		VALUES ($1, $2, 'chat', $3, $4, 'notes.txt', 'text/plain', 1)`, org.ID, org.OwnerID, channel.String(), key); err != nil {
		t.Fatalf("record %s: %v", key, err)
	}
	return key
}

// Section 7, criterion 1.
func TestARefusedDownloadIsLoggedWithWhoAndWhat(t *testing.T) {
	svc, pool, logs := loggedService(t)
	ctx := context.Background()
	mine := testsupport.SeedOrg(t, pool)
	theirs := testsupport.SeedOrg(t, pool)
	theirChannel := testsupport.SeedChannel(t, pool, theirs, "theirs", theirs.OwnerID)
	key := chatKey(theirs.ID.String(), theirChannel.String(), "secret.pdf")

	if _, err := svc.GenerateDownloadURL(ctx, mine.ID.String(), mine.OwnerID.String(), key, "", false); err == nil {
		t.Fatal("precondition: another organization's object must be refused")
	}
	lines := refusals(t, logs)
	if len(lines) != 1 {
		t.Fatalf("want exactly one file_access_refused line, got %d: %s", len(lines), logs.String())
	}
	wantLine(t, lines[0], map[string]string{
		"action":     "download_url",
		"user_id":    mine.OwnerID.String(),
		"org_id":     mine.ID.String(),
		"object_key": key,
		"reason":     "other_org",
	})
}

// Section 7, criterion 2.
func TestARefusedUploadIsLoggedWithItsParent(t *testing.T) {
	svc, pool, logs := loggedService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	outsider := testsupport.SeedUser(t, pool, org, "upload-outsider@example.test", "member")
	channel := testsupport.SeedChannel(t, pool, org, "private", org.OwnerID)

	_, err := svc.GenerateUploadURL(ctx, UploadRequest{
		OrgID: org.ID.String(), UserID: outsider.String(), Category: "chat",
		RefID: channel.String(), Filename: "notes.txt", ContentType: "text/plain", Size: 10,
	})
	if err == nil {
		t.Fatal("precondition: a non-member must be refused")
	}
	lines := refusals(t, logs)
	if len(lines) != 1 {
		t.Fatalf("want exactly one file_access_refused line, got %d: %s", len(lines), logs.String())
	}
	wantLine(t, lines[0], map[string]string{
		"action":   "upload_url",
		"user_id":  outsider.String(),
		"org_id":   org.ID.String(),
		"category": "chat",
		"ref_id":   channel.String(),
		"filename": "notes.txt",
		"reason":   "no_parent_access",
	})
}

// Section 7, criterion 3.
func TestEveryRefusingPathLogs(t *testing.T) {
	svc, pool, logs := loggedService(t)
	ctx := context.Background()

	t.Run("multipart start", func(t *testing.T) {
		logs.Reset()
		org := testsupport.SeedOrg(t, pool)
		outsider := testsupport.SeedUser(t, pool, org, "mp-outsider@example.test", "member")
		channel := testsupport.SeedChannel(t, pool, org, "private", org.OwnerID)
		_, err := svc.InitiateMultipart(ctx, UploadRequest{
			OrgID: org.ID.String(), UserID: outsider.String(), Category: "chat",
			RefID: channel.String(), Filename: "big.mp4", ContentType: "video/mp4", Size: 200 << 20,
		})
		if err == nil {
			t.Fatal("precondition: a non-member must be refused")
		}
		lines := refusals(t, logs)
		if len(lines) != 1 {
			t.Fatalf("want one line, got %d: %s", len(lines), logs.String())
		}
		wantLine(t, lines[0], map[string]string{"action": "multipart_start", "user_id": outsider.String(), "org_id": org.ID.String()})
	})

	t.Run("multipart completion", func(t *testing.T) {
		up, req := startUpload(t, svc, pool, 200<<20)
		// The uploader leaves the channel before finishing.
		if _, err := pool.Exec(ctx, `DELETE FROM channel_members WHERE channel_id = $1 AND user_id = $2`, req.RefID, req.UserID); err != nil {
			t.Fatal(err)
		}
		logs.Reset()
		if _, err := svc.CompleteMultipart(ctx, up.OrgID, up.CreatedBy, up.ID); err == nil {
			t.Fatal("precondition: completing into a channel one has left must be refused")
		}
		lines := refusals(t, logs)
		if len(lines) != 1 {
			t.Fatalf("want one line, got %d: %s", len(lines), logs.String())
		}
		wantLine(t, lines[0], map[string]string{"action": "multipart_complete", "user_id": req.UserID, "org_id": req.OrgID, "object_key": up.ObjectKey})
	})

	t.Run("record", func(t *testing.T) {
		logs.Reset()
		org := testsupport.SeedOrg(t, pool)
		theirs := testsupport.SeedOrg(t, pool)
		theirChannel := testsupport.SeedChannel(t, pool, theirs, "theirs", theirs.OwnerID)
		key := chatKey(theirs.ID.String(), theirChannel.String(), "x.pdf")
		_, err := svc.RecordAttachment(ctx, AttachmentRecord{
			OrgID: org.ID, UploadedBy: org.OwnerID, Category: "chat", RefID: theirChannel.String(),
			ObjectKey: key, Filename: "x.pdf", ContentType: "application/pdf", SizeBytes: 1,
		})
		if err == nil {
			t.Fatal("precondition: recording against another organization must be refused")
		}
		lines := refusals(t, logs)
		if len(lines) != 1 {
			t.Fatalf("want one line, got %d: %s", len(lines), logs.String())
		}
		wantLine(t, lines[0], map[string]string{"action": "record", "user_id": org.OwnerID.String(), "org_id": org.ID.String()})
	})
}

// Section 7, criterion 4.
func TestFileLogsNeverHoldAPresignedURL(t *testing.T) {
	svc, pool, logs := loggedService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	outsider := testsupport.SeedUser(t, pool, org, "presign-outsider@example.test", "member")
	channel := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)
	key := recorded(t, pool, org, channel, chatKey(org.ID.String(), channel.String(), "notes.txt"))

	allowed, err := svc.GenerateDownloadURL(ctx, org.ID.String(), org.OwnerID.String(), key, "", false)
	if err != nil {
		t.Fatalf("an allowed download: %v", err)
	}
	upload, err := svc.GenerateUploadURL(ctx, UploadRequest{
		OrgID: org.ID.String(), UserID: org.OwnerID.String(), Category: "chat",
		RefID: channel.String(), Filename: "more.txt", ContentType: "text/plain", Size: 10,
	})
	if err != nil {
		t.Fatalf("an allowed upload: %v", err)
	}
	if _, err := svc.GenerateDownloadURL(ctx, org.ID.String(), outsider.String(), key, "", false); err == nil {
		t.Fatal("precondition: a non-member's download is refused")
	}
	if _, err := svc.GenerateUploadURL(ctx, UploadRequest{
		OrgID: org.ID.String(), UserID: outsider.String(), Category: "chat",
		RefID: uuidOfNothing, Filename: "x.txt", ContentType: "text/plain", Size: 10,
	}); err == nil {
		t.Fatal("precondition: an upload to nothing is refused")
	}

	text := logs.String()
	for _, secret := range []string{"X-Amz-Signature", "X-Amz-Credential"} {
		if strings.Contains(text, secret) {
			t.Errorf("the logs hold %s: %s", secret, text)
		}
	}
	for _, raw := range []string{allowed, upload.UploadURL} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		if strings.Contains(text, u.Host+u.Path) || strings.Contains(text, u.RawQuery) {
			t.Errorf("the logs hold a presigned URL %s: %s", u.Host+u.Path, text)
		}
	}
}

// uuidOfNothing is a parent nobody can reach.
const uuidOfNothing = "00000000-0000-0000-0000-00000000dead"

// Section 7, criterion 5.
func TestAnAllowedRequestIsNotLoggedAsRefused(t *testing.T) {
	svc, pool, logs := loggedService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	outsider := testsupport.SeedUser(t, pool, org, "allowed-outsider@example.test", "member")
	channel := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)
	key := recorded(t, pool, org, channel, chatKey(org.ID.String(), channel.String(), "notes.txt"))

	if _, err := svc.GenerateDownloadURL(ctx, org.ID.String(), org.OwnerID.String(), key, "", false); err != nil {
		t.Fatalf("an allowed download: %v", err)
	}
	if lines := refusals(t, logs); len(lines) != 0 {
		t.Errorf("an allowed download was logged as refused: %v", lines)
	}

	// The refusal a client sees is unchanged: the same uniform words. And it,
	// unlike the allowed one, is logged, so the logger is not simply silent.
	_, err := svc.GenerateDownloadURL(ctx, org.ID.String(), outsider.String(), key, "", false)
	if err == nil {
		t.Fatal("precondition: a non-member's download is refused")
	}
	if got := apperrors.GetMessage(err); got != "access denied" {
		t.Errorf("the refusal says %q, want %q", got, "access denied")
	}
	if lines := refusals(t, logs); len(lines) != 1 {
		t.Errorf("want the one refusal logged, got %d: %s", len(lines), logs.String())
	}
}
