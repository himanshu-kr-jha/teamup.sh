package files

// PutStored with a size the engine did not say (-1): minio-go then plans the
// upload for the largest object S3 allows and holds a part of about 528 MiB
// in memory for it, per call. A mail attachment is at most tens of
// megabytes, so the part is set small enough that saving one costs little.

import (
	"bytes"
	"context"
	"io"
	"runtime"
	"testing"

	"github.com/google/uuid"
)

func TestPutStoredOfUnknownSizeStaysSmall(t *testing.T) {
	svc, _ := liveService(t)
	ctx := context.Background()
	body := bytes.Repeat([]byte("mail attachment "), 4096) // 64 KiB
	key := svc.AttachmentObjectKey(uuid.New(), "chat", uuid.NewString(), "notes.txt")
	t.Cleanup(func() { _ = svc.DeleteStored(context.Background(), key) })

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	n, err := svc.PutStored(ctx, key, bytes.NewReader(body), -1, "text/plain")
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if n != int64(len(body)) {
		t.Errorf("stored %d bytes, want %d", n, len(body))
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 64<<20 {
		t.Errorf("storing 64 KiB of unknown size allocated %d MiB", grew>>20)
	}
	rc, err := svc.OpenStored(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	got, _ := io.ReadAll(rc)
	if !bytes.Equal(got, body) {
		t.Errorf("the stored bytes are not the ones put")
	}
}
