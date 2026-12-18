package files

// Drive stage 2: the generic /api/files routes and Drive keys. Drive's bytes
// are served only through /api/drive, so every generic route refuses a Drive
// key (ADR 0004); the one exception is a Drive upload going up in parts, whose
// parts are signed here with Drive deciding access (spec section 2: "its
// access check asks internal/drive whether the caller is still an editor of
// that folder"). Written before the build, from .scratch/drive/spec.md
// criteria MF-5 and MF-25; the names the spec does not fix are in
// .scratch/drive/stage-2-test-contract.md.

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"

	"github.com/teamup/teamup/internal/testsupport"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// fakeDrive stands in for internal/drive's answer to "may this person still
// upload into this folder?".
type fakeDrive struct {
	mu      sync.Mutex
	allowed map[uuid.UUID]bool // folder -> may upload
	asked   []string           // "org/user/folder" for each question
}

func (f *fakeDrive) RequireUploadInto(_ context.Context, orgID, userID, folderID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, orgID.String()+"/"+userID.String()+"/"+folderID.String())
	if f.allowed[folderID] {
		return nil
	}
	return apperrors.New(apperrors.CodeNotFound, "not found")
}

var _ DriveAccess = (*fakeDrive)(nil)

func driveKey(org, item uuid.UUID, name string) string {
	return fmt.Sprintf("org-%s/drive/%s/20261218T000000Z-%s-%s", org, item, uuid.NewString()[:12], name)
}

// MF-5: GET /api/files/download-url with a Drive key is 403 and logs
// file_access_refused with reason unknown_category.
func TestMF5TheGenericDownloadRouteRefusesADriveKey(t *testing.T) {
	svc, pool, logs := loggedService(t)
	org := testsupport.SeedOrg(t, pool)
	key := driveKey(org.ID, uuid.New(), "salary.pdf")
	r := signedIn(svc, org.ID, org.OwnerID, "owner", "*")

	rec := send(t, r, http.MethodGet, "/api/files/download-url?objectKey="+url.QueryEscape(key)+"&filename=salary.pdf", nil)
	expectCode(t, rec, http.StatusForbidden)
	if strings.Contains(rec.Body.String(), "X-Amz") {
		t.Error("MF-5: no link is handed out")
	}
	lines := refusals(t, logs)
	if len(lines) != 1 {
		t.Fatalf("MF-5: one file_access_refused line, got %d: %s", len(lines), logs.String())
	}
	wantLine(t, lines[0], map[string]string{
		"action":     "download_url",
		"user_id":    org.OwnerID.String(),
		"org_id":     org.ID.String(),
		"object_key": key,
		"reason":     "unknown_category",
	})
}

// The other generic routes refuse Drive too: no upload URL, no record, no
// multipart start with category drive, and no attachment row for a Drive key.
func TestTheGenericUploadRoutesRefuseDrive(t *testing.T) {
	svc, _, pool := multipartService(t)
	org := testsupport.SeedOrg(t, pool)
	folder := uuid.New()
	r := signedIn(svc, org.ID, org.OwnerID, "owner", "*")
	body := map[string]any{"category": "drive", "refId": folder.String(), "filename": "a.txt", "contentType": "text/plain", "size": 10}

	for _, path := range []string{"/api/files/upload-url", "/api/files/multipart"} {
		if rec := send(t, r, http.MethodPost, path, body); rec.Code != http.StatusBadRequest {
			t.Errorf("POST %s with category drive: want 400, got %d: %s", path, rec.Code, rec.Body.String())
		}
	}
	key := driveKey(org.ID, uuid.New(), "a.txt")
	for _, category := range []string{"drive", "chat"} {
		rec := send(t, r, http.MethodPost, "/api/files/record", map[string]any{
			"category": category, "refId": folder.String(), "objectKey": key, "filename": "a.txt", "contentType": "text/plain", "size": 10,
		})
		if rec.Code >= 200 && rec.Code < 300 {
			t.Errorf("POST /files/record of a Drive key as %s was accepted: %s", category, rec.Body.String())
		}
	}
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM attachments WHERE object_key LIKE '%/drive/%'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("no attachments row points at a Drive key, found %d", n)
	}
}

// driveUpload is a Drive upload in parts as internal/drive starts it: a
// multipart_uploads row with category drive, the parent folder as its ref,
// and its object under the item's key.
func driveUpload(t *testing.T, svc *Service, fake *fakeStorage, orgID, userID, folder uuid.UUID) (id uuid.UUID, key string) {
	t.Helper()
	key = driveKey(orgID, uuid.New(), "recording.webm")
	storageID, err := fake.NewMultipartUpload(context.Background(), "", key, minio.PutObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	size := 40 << 20
	partSize, partCount, err := planParts(int64(size))
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.db.QueryRow(context.Background(), `
		INSERT INTO multipart_uploads (org_id, created_by, category, ref_id, object_key, storage_upload_id,
		                               filename, content_type, total_bytes, part_size, part_count)
		VALUES ($1, $2, 'drive', $3, $4, $5, 'recording.webm', 'video/webm', $6, $7, $8) RETURNING id
	`, orgID, userID, folder.String(), key, storageID, size, partSize, partCount).Scan(&id); err != nil {
		t.Fatalf("seed a Drive multipart upload: %v", err)
	}
	return id, key
}

// MF-25 (the files half): the parts of a Drive upload are signed only while
// Drive says the uploader may still upload into its folder, and Drive is asked
// every time.
func TestMF25PartsOfADriveUploadAreSignedOnlyWhileDriveAllows(t *testing.T) {
	svc, fake, pool := multipartService(t)
	org := testsupport.SeedOrg(t, pool)
	ann := testsupport.SeedUser(t, pool, org, "ann-"+uuid.NewString()[:6]+"@example.test", "member")
	folder := uuid.New()
	drive := &fakeDrive{allowed: map[uuid.UUID]bool{folder: true}}
	svc.SetDriveAccess(drive)
	id, _ := driveUpload(t, svc, fake, org.ID, ann, folder)
	r := signedIn(svc, org.ID, ann, "member")
	parts := "/api/files/multipart/" + id.String() + "/parts"

	rec := send(t, r, http.MethodPost, parts, map[string]any{"partNumbers": []int{1, 2}})
	expectCode(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"partNumber":2`) {
		t.Errorf("both parts are signed: %s", rec.Body.String())
	}
	expectCode(t, send(t, r, http.MethodGet, "/api/files/multipart/"+id.String(), nil), http.StatusOK)

	drive.mu.Lock()
	asked := append([]string(nil), drive.asked...)
	drive.allowed[folder] = false
	drive.mu.Unlock()
	want := org.ID.String() + "/" + ann.String() + "/" + folder.String()
	if len(asked) == 0 || asked[0] != want {
		t.Errorf("Drive is asked about the uploader and the folder: %v, want %s", asked, want)
	}

	rec = send(t, r, http.MethodPost, parts, map[string]any{"partNumbers": []int{3}})
	if rec.Code != http.StatusNotFound && rec.Code != http.StatusForbidden {
		t.Errorf("MF-25: signing after Drive says no: want 404 or 403, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "X-Amz-Signature") {
		t.Error("MF-25: no part URL is handed out")
	}
	if rec := send(t, r, http.MethodGet, "/api/files/multipart/"+id.String(), nil); rec.Code == http.StatusOK {
		t.Error("its progress is not shown either")
	}
}

// Without Drive wired, a Drive upload's parts are never signed.
func TestWithoutDriveADriveUploadIsRefused(t *testing.T) {
	svc, fake, pool := multipartService(t)
	org := testsupport.SeedOrg(t, pool)
	id, _ := driveUpload(t, svc, fake, org.ID, org.OwnerID, uuid.New())
	r := signedIn(svc, org.ID, org.OwnerID, "owner", "*")
	rec := send(t, r, http.MethodPost, "/api/files/multipart/"+id.String()+"/parts", map[string]any{"partNumbers": []int{1}})
	if rec.Code == http.StatusOK {
		t.Errorf("a Drive upload's parts need Drive's say-so: %s", rec.Body.String())
	}
}

// The generic completion does not finish a Drive upload: Drive's own route
// records it as an item, and no attachments row is ever written for it.
func TestTheGenericCompletionDoesNotFinishADriveUpload(t *testing.T) {
	svc, fake, pool := multipartService(t)
	org := testsupport.SeedOrg(t, pool)
	folder := uuid.New()
	svc.SetDriveAccess(&fakeDrive{allowed: map[uuid.UUID]bool{folder: true}})
	id, key := driveUpload(t, svc, fake, org.ID, org.OwnerID, folder)
	var storageID string
	if err := pool.QueryRow(context.Background(), `SELECT storage_upload_id FROM multipart_uploads WHERE id = $1`, id).Scan(&storageID); err != nil {
		t.Fatal(err)
	}
	fake.land(storageID, 1, 16<<20)
	fake.land(storageID, 2, 16<<20)
	fake.land(storageID, 3, 8<<20)
	r := signedIn(svc, org.ID, org.OwnerID, "owner", "*")
	rec := send(t, r, http.MethodPost, "/api/files/multipart/"+id.String()+"/complete", nil)
	if rec.Code >= 200 && rec.Code < 300 {
		t.Errorf("POST /files/multipart/:id/complete finished a Drive upload: %s", rec.Body.String())
	}
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM attachments WHERE object_key = $1`, key).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("no attachments row for a Drive key, found %d", n)
	}
}
