package files

// The second review of stage 11c (.scratch/mail/spec.md, section 11): a
// scan that outlasts the request answers 503 in time, a picture's scan has a
// limit of its own, a staging key recorded twice makes one row, a copy of an
// upload that is gone is not in storage, and a multipart upload assembled by
// a completion the scanner could not finish reports itself whole and is
// reclaimed when given up.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/minio/minio-go/v7"

	"github.com/teamup/teamup/internal/virusscan"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// stalledScanner never answers: a scan waits until its context ends, as one
// queued behind busy turns or a database reload does.
type stalledScanner struct{}

func (stalledScanner) Scan(ctx context.Context, r io.Reader, _ int64) (virusscan.Verdict, error) {
	_, _ = io.Copy(io.Discard, r)
	<-ctx.Done()
	return virusscan.Verdict{}, fmt.Errorf("%w: %w", virusscan.ErrUnavailable, ctx.Err())
}
func (stalledScanner) Ping(context.Context) error { return nil }
func (stalledScanner) Version(context.Context) (virusscan.Version, error) {
	return virusscan.Version{Engine: "1.4.7"}, nil
}

// A request whose own deadline passes while its scan waits answers that the
// scanner is not answering, so the page asks again, and the bytes stay.
func TestScanPastTheRequestDeadlineIsScannerUnavailable(t *testing.T) {
	w := newVirusWorld(t, stalledScanner{})
	data := pngWith("slow")
	key := w.upload(w.org.OwnerID, "chat", "slow.png", data)

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_, err := w.svc.RecordAttachment(ctx, AttachmentRecord{
		OrgID: w.org.ID, UploadedBy: w.org.OwnerID, Category: "chat", RefID: w.channel.String(),
		ObjectKey: key, Filename: "slow.png", ContentType: "image/png", SizeBytes: int64(len(data)),
	})
	if !apperrors.IsCode(err, apperrors.CodeScannerUnavailable) || apperrors.HTTPStatus(err) != http.StatusServiceUnavailable {
		t.Fatalf("a scan past the request's deadline is 503 SCANNER_UNAVAILABLE: %v", err)
	}
	if !w.inStorage(key) || w.count(`SELECT COUNT(*) FROM attachments WHERE org_id = $1`, w.org.ID) != 0 {
		t.Error("the staging bytes stay, and nothing is recorded")
	}
}

// A picture's scan, inside a request that keeps the server's 30 seconds,
// gives up after BodyScanTimeout with the scanner's words.
func TestPictureScanTimesOut(t *testing.T) {
	was := BodyScanTimeout
	BodyScanTimeout = 200 * time.Millisecond
	t.Cleanup(func() { BodyScanTimeout = was })

	start := time.Now()
	err := ScanBody(context.Background(), stalledScanner{}, nil, [16]byte{}, virusscan.SourcePicture, "That picture", pngWith("avatar"))
	if !apperrors.IsCode(err, apperrors.CodeScannerUnavailable) || apperrors.GetMessage(err) != ScannerUnavailableSentence {
		t.Fatalf("a picture's scan that does not answer is 503 with the sentence: %v", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("it gives up at its own limit, not later: %s", took)
	}
}

// Recording one staging key twice, again after a lost answer or twice at
// once, answers one row: nothing is copied, recorded or charged twice.
func TestRecordingAStagingKeyTwiceMakesOneRow(t *testing.T) {
	w := newVirusWorld(t, nil)
	data := pngWith("twice")

	key := w.upload(w.org.OwnerID, "chat", "twice.png", data)
	first := w.record(w.org.OwnerID, "chat", key, "twice.png", len(data))
	expectCode(t, first, http.StatusCreated)
	again := w.record(w.org.OwnerID, "chat", key, "twice.png", len(data))
	expectCode(t, again, http.StatusCreated)
	var a, b Attachment
	_ = json.Unmarshal(first.Body.Bytes(), &a)
	_ = json.Unmarshal(again.Body.Bytes(), &b)
	if a.ID != b.ID || a.ObjectKey != b.ObjectKey {
		t.Errorf("a record again after a lost answer is the same row: %+v then %+v", a, b)
	}

	key = w.upload(w.org.OwnerID, "chat", "together.png", data)
	// The routers are made before the two requests go, as a server's is:
	// making one sets gin's mode, which is not for two goroutines at once.
	routers := []*gin.Engine{w.as(w.org.OwnerID), w.as(w.org.OwnerID)}
	var wg sync.WaitGroup
	recs := make([]*httptest.ResponseRecorder, 2)
	for i := range recs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			recs[i] = send(t, routers[i], http.MethodPost, "/api/files/record", map[string]any{
				"category": "chat", "refId": w.channel.String(), "objectKey": key, "filename": "together.png",
				"contentType": "image/png", "size": len(data),
			})
		}(i)
	}
	wg.Wait()
	ids := map[string]bool{}
	for _, rec := range recs {
		if rec.Code != http.StatusCreated {
			t.Errorf("both records at once are answered with the row: %d %s", rec.Code, rec.Body.String())
			continue
		}
		var x Attachment
		_ = json.Unmarshal(rec.Body.Bytes(), &x)
		ids[x.ID.String()] = true
	}
	if len(ids) != 1 {
		t.Errorf("one row for both: %v", ids)
	}
	if n := w.count(`SELECT COUNT(*) FROM attachments WHERE org_id = $1 AND filename = 'together.png'`, w.org.ID); n != 1 {
		t.Errorf("one row, not %d", n)
	}
	if n := len(w.objectsLike("together.png")); n != 1 {
		t.Errorf("one checked copy is kept, not %d", n)
	}
}

// objectsLike lists the channel's objects whose key ends with name.
func (w *virusWorld) objectsLike(name string) []string {
	w.t.Helper()
	var out []string
	prefix := fmt.Sprintf("org-%s/chat/%s/", w.org.ID, w.channel)
	for o := range w.core.Client.ListObjects(context.Background(), w.svc.bucketName, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		if o.Err != nil {
			w.t.Fatalf("list %s: %v", prefix, o.Err)
		}
		if len(o.Key) >= len(name) && o.Key[len(o.Key)-len(name):] == name {
			out = append(out, o.Key)
		}
	}
	return out
}

// A staging key with nothing under it any more is not in storage, said so,
// not the scanner or storage being down.
func TestCopyOfAMissingUploadIsNotInStorage(t *testing.T) {
	w := newVirusWorld(t, nil)
	key := fmt.Sprintf("org-%s/chat/%s/20261231T000000Z-0123456789ab-gone.png", w.org.ID, w.channel)
	_, err := w.svc.CheckStored(context.Background(), Stored{OrgID: w.org.ID, Key: key, Name: "gone.png", Size: 10, Outcome: "sent", Source: virusscan.SourceChat})
	if !apperrors.IsCode(err, apperrors.CodeBadRequest) || apperrors.GetMessage(err) != "that upload is not in storage" {
		t.Fatalf("a copy of nothing is 400 \"that upload is not in storage\": %v", err)
	}
}

// Assembled by a completion the scanner could not finish: its status says
// every part is there, so the page only finishes it again.
func TestStatusOfAnAssembledUpload(t *testing.T) {
	w := newVirusWorld(t, nil)
	w.fake.Down(true)
	up := w.startMultipart(w.org.OwnerID, "film.png", pngWith(string(make([]byte, 8192))))
	expectCode(t, w.complete(w.org.OwnerID, up.ID), http.StatusServiceUnavailable)

	rec := send(t, w.as(w.org.OwnerID), http.MethodGet, "/api/files/multipart/"+up.ID.String(), nil)
	expectCode(t, rec, http.StatusOK)
	var status MultipartStatus
	_ = json.Unmarshal(rec.Body.Bytes(), &status)
	if len(status.Uploaded) != up.PartCount {
		t.Errorf("every part is reported there: %+v of %d", status.Uploaded, up.PartCount)
	}
}

// Giving up an upload assembled by a completion the scanner could not
// finish takes its object too.
func TestAbortAfterAssemblyRemovesTheObject(t *testing.T) {
	w := newVirusWorld(t, nil)
	w.fake.Down(true)
	up := w.startMultipart(w.org.OwnerID, "film.png", pngWith(string(make([]byte, 8192))))
	expectCode(t, w.complete(w.org.OwnerID, up.ID), http.StatusServiceUnavailable)
	if !w.inStorage(up.ObjectKey) {
		t.Fatal("the assembled object is there before the upload is given up")
	}
	expectCode(t, send(t, w.as(w.org.OwnerID), http.MethodDelete, "/api/files/multipart/"+up.ID.String(), nil), http.StatusOK)
	if w.inStorage(up.ObjectKey) {
		t.Error("the assembled object goes with the upload")
	}
}
