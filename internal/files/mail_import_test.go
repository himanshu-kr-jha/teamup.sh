package files

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Mail stage 10, slice 10c: a file to bring in is staged with the resumable
// multipart upload, under a category that no generic route serves, and is
// the uploader's alone until their import takes it.

func mailImportUpload(t *testing.T, svc *Service, orgID, userID uuid.UUID, size int64) *MultipartUpload {
	t.Helper()
	up, err := svc.StartMailImportUpload(context.Background(), orgID, userID, "takeout-001.zip", size)
	if err != nil {
		t.Fatalf("start the upload: %v", err)
	}
	return up
}

func TestMailImportUploadIsTheUploadersToSign(t *testing.T) {
	svc, _, pool := multipartService(t)
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedUser(t, pool, org, "other@example.test", "member")
	up := mailImportUpload(t, svc, org.ID, org.OwnerID, 300<<20)
	if up.Category != MailImportCategory || up.PartCount < 1 {
		t.Fatalf("the upload's plan: %+v", up)
	}
	if !strings.Contains(up.ObjectKey, "/"+MailImportCategory+"/") {
		t.Errorf("the key marks it as a mail import file: %s", up.ObjectKey)
	}
	if parts, err := svc.SignParts(context.Background(), org.ID, org.OwnerID, up.ID, []int{1}); err != nil || len(parts) != 1 {
		t.Errorf("the uploader signs a part: %v %v", parts, err)
	}
	var ae *apperrors.AppError
	if _, err := svc.SignParts(context.Background(), org.ID, other, up.ID, []int{1}); !errors.As(err, &ae) || ae.Code != apperrors.CodeNotFound {
		t.Errorf("another member of the organization gets nothing: %v", err)
	}
}

func TestMailImportUploadSizeLimits(t *testing.T) {
	svc, _, pool := multipartService(t)
	org := testsupport.SeedOrg(t, pool)
	for _, size := range []int64{0, -1, MailImportMaxBytes + 1} {
		if _, err := svc.StartMailImportUpload(context.Background(), org.ID, org.OwnerID, "x.mbox", size); err == nil {
			t.Errorf("a file of %d bytes is refused", size)
		}
	}
	if _, err := svc.StartMailImportUpload(context.Background(), org.ID, org.OwnerID, "x.mbox", MailImportMaxBytes); err != nil {
		t.Errorf("a file of exactly 50 GB is taken: %v", err)
	}
}

// Only the mail import's own completion finishes it, and its finished upload
// can be claimed once, by its uploader.
func TestMailImportUploadIsFinishedAndClaimedOnce(t *testing.T) {
	svc, fake, pool := multipartService(t)
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedUser(t, pool, org, "other@example.test", "member")
	ctx := context.Background()
	up := mailImportUpload(t, svc, org.ID, org.OwnerID, 40<<20)
	if _, err := svc.CompleteMultipart(ctx, org.ID, org.OwnerID, up.ID); err == nil {
		t.Error("the generic completion does not finish a mail import's upload")
	}
	for n := 1; n <= up.PartCount; n++ {
		fake.land(up.storageUploadID, n, partLength(up.TotalBytes, up.PartSize, up.PartCount, n))
	}
	file, err := svc.CompleteMailImportUpload(ctx, org.ID, org.OwnerID, up.ID)
	if err != nil {
		t.Fatalf("finish the upload: %v", err)
	}
	if file.ID != up.ID || file.Key != up.ObjectKey || file.Size != up.TotalBytes || file.Filename != "takeout-001.zip" {
		t.Errorf("the finished file: %+v", file)
	}
	if _, err := svc.ClaimMailImportUpload(ctx, nil, org.ID, other, up.ID); err == nil {
		t.Error("another member cannot claim it")
	}
	if got, err := svc.ClaimMailImportUpload(ctx, nil, org.ID, org.OwnerID, up.ID); err != nil || got.Key != up.ObjectKey {
		t.Errorf("the uploader claims it: %v %v", got, err)
	}
	if _, err := svc.ClaimMailImportUpload(ctx, nil, org.ID, org.OwnerID, up.ID); err == nil {
		t.Error("a claimed upload is claimed once")
	}
}

func TestAnUnfinishedMailImportUploadCannotBeClaimed(t *testing.T) {
	svc, _, pool := multipartService(t)
	org := testsupport.SeedOrg(t, pool)
	up := mailImportUpload(t, svc, org.ID, org.OwnerID, 40<<20)
	if _, err := svc.ClaimMailImportUpload(context.Background(), nil, org.ID, org.OwnerID, up.ID); err == nil {
		t.Error("an upload that is not finished is not a file")
	}
}

// A finished file nobody started an import with is deleted with the sweep of
// abandoned uploads, object and all.
func TestAbandonedMailImportFileIsDeleted(t *testing.T) {
	svc, fake, pool := multipartService(t)
	org := testsupport.SeedOrg(t, pool)
	ctx := context.Background()
	up := mailImportUpload(t, svc, org.ID, org.OwnerID, 40<<20)
	for n := 1; n <= up.PartCount; n++ {
		fake.land(up.storageUploadID, n, partLength(up.TotalBytes, up.PartSize, up.PartCount, n))
	}
	if _, err := svc.CompleteMailImportUpload(ctx, org.ID, org.OwnerID, up.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE multipart_uploads SET created_at = NOW() - $2::interval WHERE id = $1`,
		up.ID, (MailImportKept + time.Hour).String()); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SweepAbandonedMultipartUploads(ctx, 0); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, k := range fake.removed {
		found = found || k == up.ObjectKey
	}
	if !found {
		t.Errorf("the finished file's object is removed: %v", fake.removed)
	}
}

func TestTheGenericRoutesRefuseAMailImportKey(t *testing.T) {
	svc, _, pool := multipartService(t)
	org := testsupport.SeedOrg(t, pool)
	r := signedIn(svc, org.ID, org.OwnerID, "owner", "*")
	body := map[string]any{"category": MailImportCategory, "refId": org.OwnerID.String(), "filename": "a.mbox", "contentType": "text/plain", "size": 10}
	for _, path := range []string{"/api/files/upload-url", "/api/files/multipart"} {
		if rec := send(t, r, http.MethodPost, path, body); rec.Code != http.StatusBadRequest {
			t.Errorf("POST %s with a mail import category: want 400, got %d: %s", path, rec.Code, rec.Body.String())
		}
	}
}

// finishedMailImportUpload is a mail import upload with every part landed
// and completed.
func finishedMailImportUpload(t *testing.T, svc *Service, fake *fakeStorage, orgID, userID uuid.UUID) *MultipartUpload {
	t.Helper()
	up := mailImportUpload(t, svc, orgID, userID, 40<<20)
	for n := 1; n <= up.PartCount; n++ {
		fake.land(up.storageUploadID, n, partLength(up.TotalBytes, up.PartSize, up.PartCount, n))
	}
	if _, err := svc.CompleteMailImportUpload(context.Background(), orgID, userID, up.ID); err != nil {
		t.Fatal(err)
	}
	return up
}

// The claim is part of the transaction that makes the import: rolled back,
// the upload is still there to claim, and so still found by the sweep.
func TestMailImportClaimRolledBackKeepsTheUpload(t *testing.T) {
	svc, fake, pool := multipartService(t)
	org := testsupport.SeedOrg(t, pool)
	ctx := context.Background()
	up := finishedMailImportUpload(t, svc, fake, org.ID, org.OwnerID)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ClaimMailImportUpload(ctx, tx, org.ID, org.OwnerID, up.ID); err != nil {
		t.Fatalf("claim in the transaction: %v", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.ClaimMailImportUpload(ctx, nil, org.ID, org.OwnerID, up.ID); err != nil || got.Key != up.ObjectKey {
		t.Errorf("after the rollback the upload is claimed again: %v %v", got, err)
	}
}

// A mail import's upload, finished or not, is kept 7 days, as long as the
// spec keeps its file, not the 24 hours of other uploads.
func TestMailImportUploadKeptSevenDays(t *testing.T) {
	svc, fake, pool := multipartService(t)
	org := testsupport.SeedOrg(t, pool)
	ctx := context.Background()
	slow := mailImportUpload(t, svc, org.ID, org.OwnerID, 40<<20)
	done := finishedMailImportUpload(t, svc, fake, org.ID, org.OwnerID)
	for _, id := range []uuid.UUID{slow.ID, done.ID} {
		if _, err := pool.Exec(ctx, `UPDATE multipart_uploads SET created_at = NOW() - interval '3 days' WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.SweepAbandonedMultipartUploads(ctx, 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM multipart_uploads WHERE id = ANY($1)`, []uuid.UUID{slow.ID, done.ID}).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 || len(fake.aborted) != 0 || len(fake.removed) != 0 {
		t.Errorf("both kept after 3 days: %d rows, aborted %v, removed %v", n, fake.aborted, fake.removed)
	}
	if _, err := pool.Exec(ctx, `UPDATE multipart_uploads SET created_at = NOW() - interval '8 days' WHERE id = ANY($1)`, []uuid.UUID{slow.ID, done.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SweepAbandonedMultipartUploads(ctx, 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if len(fake.aborted) != 1 || len(fake.removed) != 1 {
		t.Errorf("both gone after 8 days: aborted %v, removed %v", fake.aborted, fake.removed)
	}
}

// What a failed read answers never holds the key, which carries the
// person's file name.
func TestOpenMailImportFileErrorHidesTheKey(t *testing.T) {
	cfg := browserFacingConfig()
	cfg.InternalEndpoint = "127.0.0.1:1"
	svc := NewService(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := svc.OpenMailImportFile(ctx, "org-1/mail_import/u/secret-holiday-letters.mbox")
	if err == nil {
		t.Fatal("storage that does not answer is an error")
	}
	if strings.Contains(err.Error(), "secret-holiday-letters") || strings.Contains(err.Error(), "mail_import/") {
		t.Errorf("the error names the key: %v", err)
	}
}

// The start screen's estimate reads a finished upload without taking it:
// only its uploader sees it, an unfinished one is not there, and it can be
// claimed afterwards.
func TestFinishedMailImportUploadIsReadNotTaken(t *testing.T) {
	svc, fake, pool := multipartService(t)
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedUser(t, pool, org, "other@example.test", "member")
	ctx := context.Background()
	going := mailImportUpload(t, svc, org.ID, org.OwnerID, 40<<20)
	if _, err := svc.FinishedMailImportUpload(ctx, org.ID, org.OwnerID, going.ID); err == nil {
		t.Error("an upload still going is not finished")
	}
	up := finishedMailImportUpload(t, svc, fake, org.ID, org.OwnerID)
	if _, err := svc.FinishedMailImportUpload(ctx, org.ID, other, up.ID); err == nil {
		t.Error("another member does not see somebody's upload")
	}
	for range 2 {
		got, err := svc.FinishedMailImportUpload(ctx, org.ID, org.OwnerID, up.ID)
		if err != nil || got.Filename != "takeout-001.zip" || got.Size != 40<<20 {
			t.Fatalf("the uploader reads its name and size: %+v %v", got, err)
		}
	}
	if got, err := svc.ClaimMailImportUpload(ctx, nil, org.ID, org.OwnerID, up.ID); err != nil || got.Key != up.ObjectKey {
		t.Errorf("after being read it is still there to claim: %v %v", got, err)
	}
}
