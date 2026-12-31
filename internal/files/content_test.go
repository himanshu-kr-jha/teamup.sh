package files

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"

	"github.com/teamup/teamup/internal/testsupport"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Every kind shown in place is checked, and nothing else is: a kind added to
// inlineTypes without a rule here would be shown in place unchecked.
func TestEveryKindShownInPlaceHasAContentRule(t *testing.T) {
	for ext := range inlineTypes {
		if _, ok := ContentKind("x" + ext); !ok {
			t.Errorf("%s is shown in place but has no content rule", ext)
		}
	}
	for ext := range contentKinds {
		if _, ok := inlineTypes[ext]; !ok {
			t.Errorf("%s has a content rule but is never shown in place", ext)
		}
	}
}

// A real file of every kind passes, whatever follows its first bytes.
func TestARealFileOfEveryKindIsWhatItsNameSays(t *testing.T) {
	for ext := range contentKinds {
		name := "real" + ext
		if !ContentMatches(name, testsupport.Sample(ext)) {
			t.Errorf("a real %s file was refused", ext)
		}
		if !ContentMatches(strings.ToUpper(name), testsupport.Genuine(name, SniffBytes)) {
			t.Errorf("a real %s file named in capitals, cut at the sniffed length, was refused", ext)
		}
	}
}

// Inside a family the formats overlap and real files are labelled loosely;
// none of these is a fake.
func TestOverlappingFormatsInsideAFamilyPass(t *testing.T) {
	for _, tc := range []struct{ name, really string }{
		{"clip.mov", ".mp4"},
		{"clip.mp4", ".mov"},
		{"song.mp4", ".m4a"},
		{"song.m4a", ".mp4"},
		{"clip.m4v", ".mp4"},
		{"song.aac", ".m4a"},
		{"song.ogg", ".opus"},
		{"song.opus", ".ogg"},
		{"song.oga", ".ogv"},
		{"photo.jpeg", ".jpg"},
	} {
		if !ContentMatches(tc.name, testsupport.Sample(tc.really)) {
			t.Errorf("%s holding a real %s file was refused", tc.name, tc.really)
		}
	}
}

// Across families nothing passes: a page, a script or a program is not a
// picture or a PDF, and one picture is not another.
func TestAFakeIsRefused(t *testing.T) {
	exe := append([]byte("MZ\x90\x00\x03\x00\x00\x00\x04\x00\x00\x00\xff\xff\x00\x00"), bytes.Repeat([]byte{0}, 200)...)
	for _, tc := range []struct {
		what, name string
		head       []byte
	}{
		{"a page named as a picture", "holiday.png", []byte("<!doctype html><html><script>alert(document.cookie)</script></html>")},
		{"an SVG named as a picture", "logo.png", []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`)},
		{"a script named as a PDF", "invoice.pdf", []byte("#!/bin/sh\ncurl https://example.test/x | sh\n")},
		{"a program named as a picture", "photo.jpg", exe},
		{"plain text named as a video", "clip.mp4", []byte("this is not a video at all, just words")},
		{"a JPEG named as a PNG", "holiday.png", testsupport.Sample(".jpg")},
		{"a PDF named as a picture", "scan.png", testsupport.Sample(".pdf")},
		{"a picture named as a PDF", "scan.pdf", testsupport.Sample(".png")},
		{"a video named as a picture", "photo.gif", testsupport.Sample(".mp4")},
		{"a WAV named as an MP3", "song.mp3", testsupport.Sample(".wav")},
		{"filler named as a picture", "photo.webp", bytes.Repeat([]byte("d"), 100)},
	} {
		if ContentMatches(tc.name, tc.head) {
			t.Errorf("%s (%s) was accepted", tc.what, tc.name)
		}
	}
}

func TestAnEmptyFileOfAKindShownInPlaceIsRefused(t *testing.T) {
	for ext := range contentKinds {
		if ContentMatches("empty"+ext, nil) {
			t.Errorf("an empty %s file was accepted", ext)
		}
	}
}

// Anything not shown in place is served as a download whatever it holds, so
// it is not looked at.
func TestOtherKindsAreNotChecked(t *testing.T) {
	for _, name := range []string{"setup.exe", "notes.txt", "page.html", "archive.zip", "README", "drawing.svg"} {
		if _, checked := ContentKind(name); checked {
			t.Errorf("%s is checked; only kinds shown in place are", name)
		}
		if !ContentMatches(name, nil) || !ContentMatches(name, []byte("<script>")) {
			t.Errorf("%s was refused", name)
		}
	}
}

func TestTheRefusalSaysWhatTheFileIsNot(t *testing.T) {
	for _, tc := range []struct{ name, outcome, want string }{
		{"holiday.png", "sent", "holiday.png is not really a PNG image, so it was not sent."},
		{"plan.pdf", "added", "plan.pdf is not really a PDF document, so it was not added."},
		{"clip.MOV", "sent", "clip.MOV is not really a QuickTime video, so it was not sent."},
	} {
		err := MismatchError(tc.name, false, tc.outcome)
		if !apperrors.IsCode(err, apperrors.CodeFileMismatch) || apperrors.GetMessage(err) != tc.want {
			t.Errorf("got %v, want %q", err, tc.want)
		}
		if got := apperrors.GetDetails(err)["filename"]; got != tc.name {
			t.Errorf("the refusal names %v, want %s", got, tc.name)
		}
		if apperrors.HTTPStatus(err) != http.StatusUnprocessableEntity {
			t.Errorf("a mismatch answers %d", apperrors.HTTPStatus(err))
		}
	}
	if got := apperrors.GetMessage(MismatchError("blank.png", true, "sent")); got != "blank.png is empty, so it was not sent." {
		t.Errorf("an empty file: %q", got)
	}
}

// Recording a chat file reads its start from storage: a fake is refused in
// words, and its bytes are removed, since nobody may be shown them.
func TestRecordingAFakePictureRefusesItAndRemovesIt(t *testing.T) {
	svc := accessService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, svc.db)
	channel := testsupport.SeedChannel(t, svc.db, org, "general", org.OwnerID)
	key := "org-" + org.ID.String() + "/chat/" + channel.String() + "/20261219T000000Z-0123456789ab-holiday.png"
	store := &fakeStore{size: 120, heads: map[string][]byte{key: []byte("<html><script>alert(1)</script></html>")}}
	svc.store = store

	_, err := svc.RecordAttachment(ctx, AttachmentRecord{
		OrgID: org.ID, UploadedBy: org.OwnerID, Category: "chat", RefID: channel.String(),
		ObjectKey: key, Filename: "holiday.png", ContentType: "image/png", SizeBytes: 120,
	})
	if !apperrors.IsCode(err, apperrors.CodeFileMismatch) {
		t.Fatalf("a page named holiday.png was recorded: %v", err)
	}
	if got := apperrors.GetMessage(err); got != "holiday.png is not really a PNG image, so it was not sent." {
		t.Errorf("the refusal says %q", got)
	}
	// Its staging key, and the copy it was checked as.
	if len(store.removed) != 2 || store.removed[1] != key {
		t.Errorf("the fake was not removed from storage: %v", store.removed)
	}
	var n int
	if err := svc.db.QueryRow(ctx, `SELECT COUNT(*) FROM attachments WHERE object_key = $1`, key).Scan(&n); err != nil || n != 0 {
		t.Errorf("a row was written for the fake: %d (%v)", n, err)
	}
}

// A multipart upload is checked once assembled, before it is recorded.
func TestCompletingAFakeMultipartVideoRefusesIt(t *testing.T) {
	svc, fake, pool := multipartService(t)
	ctx := context.Background()
	up, req := startUpload(t, svc, pool, 40<<20)
	storageID := storageUploadID(t, pool, up.ID)
	for n := 1; n <= up.PartCount; n++ {
		fake.land(storageID, n, partLength(up.TotalBytes, up.PartSize, up.PartCount, n))
	}
	fake.mu.Lock()
	fake.heads = map[string][]byte{up.ObjectKey: []byte("MZ\x90\x00 this is a program, not a video")}
	fake.mu.Unlock()

	_, err := svc.CompleteMultipart(ctx, uuid.MustParse(req.OrgID), uuid.MustParse(req.UserID), up.ID)
	if !apperrors.IsCode(err, apperrors.CodeFileMismatch) {
		t.Fatalf("a program named standup.mp4 was recorded: %v", err)
	}
	if got := apperrors.GetMessage(err); got != "standup.mp4 is not really an MP4 video, so it was not sent." {
		t.Errorf("the refusal says %q", got)
	}
	fake.mu.Lock()
	_, stored := fake.objects[up.ObjectKey]
	fake.mu.Unlock()
	if stored {
		t.Error("the fake is still in storage")
	}
}

// Against real object storage: the start really is read with a ranged GET, a
// real picture is recorded, and a fake one is refused and gone.
func TestLiveAFakePictureIsRefusedAndDeletedARealOneIsKept(t *testing.T) {
	svc, core := liveService(t)
	ctx := context.Background()
	req, orgID, userID := liveChatUpload(t, svc, 1)

	put := func(name string, body []byte) string {
		r := req
		r.Filename = name
		r.ContentType = "image/png"
		r.Size = int64(len(body))
		up, err := svc.GenerateUploadURL(ctx, r)
		if err != nil {
			t.Fatalf("presign %s: %v", name, err)
		}
		t.Cleanup(func() { _ = core.RemoveObject(ctx, svc.bucketName, up.ObjectKey, minio.RemoveObjectOptions{}) })
		if code, body := putPart(t, up.UploadURL, body); code != http.StatusOK {
			t.Fatalf("PUT %s: %d %s", name, code, body)
		}
		return up.ObjectKey
	}
	record := func(key, name string, size int) error {
		_, err := svc.RecordAttachment(ctx, AttachmentRecord{
			OrgID: orgID, UploadedBy: userID, Category: "chat", RefID: req.RefID,
			ObjectKey: key, Filename: name, ContentType: "image/png", SizeBytes: int64(size),
		})
		return err
	}

	// Larger than what is read, so only the start crosses the network.
	picture := testsupport.Genuine("real.png", 64<<10)
	if err := record(put("real.png", picture), "real.png", len(picture)); err != nil {
		t.Fatalf("a real picture was refused: %v", err)
	}

	fake := bytes.Repeat([]byte("<script>alert(document.domain)</script>"), 100)
	key := put("holiday.png", fake)
	err := record(key, "holiday.png", len(fake))
	if !apperrors.IsCode(err, apperrors.CodeFileMismatch) || apperrors.GetMessage(err) != "holiday.png is not really a PNG image, so it was not sent." {
		t.Fatalf("a page named holiday.png: %v", err)
	}
	if _, err := core.StatObject(ctx, svc.bucketName, key, minio.StatObjectOptions{}); err == nil {
		t.Error("the fake is still in storage")
	}
}
