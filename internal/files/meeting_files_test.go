package files

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"
)

// A meeting's files belong to the calls service, which decides who may open
// them. The files routes do not know that rule, so they refuse every key under
// meetings/, whoever asks.
func TestTheFilesRoutesNeverServeAMeetingsFile(t *testing.T) {
	org, call := uuid.New(), uuid.New()
	svc := NewService(Config{Endpoint: "storage.example.test", Bucket: "b", AccessKey: "k", SecretKey: "s"})
	key := svc.MeetingFileKey(org, call, "deck.pdf")
	if !strings.HasPrefix(key, "org-"+org.String()+"/meetings/"+call.String()+"/") || !strings.HasSuffix(key, "-deck.pdf") {
		t.Fatalf("a meeting's file is kept under its organization and call: %s", key)
	}
	if _, _, err := parseObjectKey(key, org); err == nil {
		t.Errorf("the files routes take a meeting's key: %s", key)
	}
	if err := svc.validateObjectAccess(context.Background(), org.String(), uuid.NewString(), key); err == nil {
		t.Errorf("the files routes would hand out a meeting's file")
	}
	for _, category := range []string{"meetings"} {
		if err := svc.validateAccess(context.Background(), UploadRequest{OrgID: org.String(), UserID: uuid.NewString(), Category: category, RefID: call.String()}); err == nil {
			t.Errorf("the files routes would take an upload into %s", category)
		}
	}
	// A name with a path in it is only a name.
	if k := svc.MeetingFileKey(org, call, "../../org-other/chat/x.png"); strings.Count(k, "/") != 3 || strings.Contains(k, "..") {
		t.Errorf("a name cannot reach out of its call: %s", k)
	}
}

// A meeting file goes up in one request, so it may be as large as the largest
// single upload and no larger, whatever the overall cap.
func TestAMeetingFileIsAsLargeAsOneUploadMayBe(t *testing.T) {
	small := NewService(Config{MaxUploadBytes: 4 << 20})
	if got := small.MeetingFileLimit(); got != 4<<20 {
		t.Errorf("under a small overall cap: %d", got)
	}
	big := NewService(Config{MaxUploadBytes: 5 << 30})
	if got := big.MeetingFileLimit(); got != DefaultMultipartThreshold {
		t.Errorf("under a large overall cap: %d", got)
	}
	if _, _, _, err := big.PresignMeetingFileUpload(context.Background(), "org-x/meetings/y/z.png", DefaultMultipartThreshold+1, "image/png"); err == nil ||
		!strings.Contains(err.Error(), "16 MB") {
		t.Errorf("a file over the limit is refused in plain words: %v", err)
	}
}

// Against a real object store: the size is signed into the upload, what is
// stored is measured, and a file is served in place only when it cannot carry
// script.
func TestLiveAMeetingFileGoesUpAndComesBackSafely(t *testing.T) {
	svc, core := liveService(t)
	ctx := context.Background()
	org, call := uuid.New(), uuid.New()

	put := func(name, sentType string, body []byte, declared int64) (string, int) {
		key := svc.MeetingFileKey(org, call, name)
		t.Cleanup(func() { _ = core.RemoveObject(ctx, svc.bucketName, key, minio.RemoveObjectOptions{}) })
		url, headers, expires, err := svc.PresignMeetingFileUpload(ctx, key, declared, sentType)
		if err != nil {
			t.Fatalf("presign: %v", err)
		}
		if time.Until(expires) <= 0 || headers["Content-Type"] != sentType {
			t.Fatalf("the upload's terms: %v %+v", expires, headers)
		}
		req, _ := http.NewRequest(http.MethodPut, url, bytes.NewReader(body))
		req.ContentLength = int64(len(body))
		req.Header.Set("Content-Type", sentType)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("PUT: %v", err)
		}
		resp.Body.Close()
		return key, resp.StatusCode
	}

	if _, code := put("big.png", "image/png", bytes.Repeat([]byte("x"), 200), 100); code != http.StatusForbidden {
		t.Errorf("more bytes than were declared are refused by storage: %d", code)
	}

	key, code := put("chart.png", "image/png", []byte("\x89PNG...."), 8)
	if code != http.StatusOK {
		t.Fatalf("PUT: %d", code)
	}
	if n, err := svc.StoredSize(ctx, key); err != nil || n != 8 {
		t.Errorf("what is stored is measured: %d %v", n, err)
	}
	if _, err := svc.StoredSize(ctx, svc.MeetingFileKey(org, call, "never.png")); err == nil {
		t.Errorf("a file never uploaded has no size")
	}
	link, err := svc.PresignMeetingFileRead(ctx, key, "chart.png", true, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if ct, cd := served(t, link); ct != "image/png" || !strings.HasPrefix(cd, "inline") {
		t.Errorf("a picture is shown in place: %q %q", ct, cd)
	}

	page, code := put("x.html", "text/html", []byte("<script>alert(1)</script>"), 25)
	if code != http.StatusOK {
		t.Fatalf("PUT: %d", code)
	}
	for _, inline := range []bool{true, false} {
		link, err := svc.PresignMeetingFileRead(ctx, page, "x.html", inline, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if ct, cd := served(t, link); strings.Contains(ct, "html") || !strings.HasPrefix(cd, "attachment") {
			t.Errorf("inline=%v: a page is never served as one: %q %q", inline, ct, cd)
		}
	}

	svc.RemoveStored(ctx, key)
	if _, err := svc.StoredSize(ctx, key); err == nil {
		t.Errorf("a removed file is gone")
	}
}
