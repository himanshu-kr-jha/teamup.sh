package files

import (
	"context"
	"net/url"
	"path"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"

	"github.com/teamup/teamup/internal/testsupport"
)

// fakeStore stands in for the bytes in object storage. Nothing here reaches a
// real MinIO, so what the store reports about an object is scripted.
type fakeStore struct {
	size    int64
	missing bool
	removed []string
	// heads is what an object starts with, by key. An object not named here
	// starts as a genuine file of the kind its name says.
	heads map[string][]byte
}

func (f *fakeStore) StatObject(_ context.Context, _, object string, _ minio.StatObjectOptions) (minio.ObjectInfo, error) {
	if f.missing || f.gone(object) {
		return minio.ObjectInfo{}, minio.ErrorResponse{Code: "NoSuchKey", StatusCode: 404}
	}
	return minio.ObjectInfo{Key: object, Size: f.size}, nil
}

func (f *fakeStore) RemoveObject(_ context.Context, _, object string, _ minio.RemoveObjectOptions) error {
	f.removed = append(f.removed, object)
	return nil
}

func (f *fakeStore) BucketExists(_ context.Context, _ string) (bool, error) { return true, nil }

// gone says an object was removed: nothing is there any more.
func (f *fakeStore) gone(object string) bool {
	for _, k := range f.removed {
		if k == object {
			return true
		}
	}
	return false
}

// CopyStored copies what an object starts with; its size is scripted anyway.
func (f *fakeStore) CopyStored(_ context.Context, _, src, dst string) error {
	if f.missing || f.gone(src) {
		return minio.ErrorResponse{Code: "NoSuchKey", StatusCode: 404}
	}
	if body, ok := f.heads[src]; ok {
		f.heads[dst] = body
	}
	return nil
}

func (f *fakeStore) ReadHead(_ context.Context, _, object string, n int64) ([]byte, error) {
	return headOf(f.heads, object, n), nil
}

// headOf is the first n bytes of an object a fake holds: what heads says it
// starts with, or else a genuine file of the kind its name says. The sizes a
// fake reports are scripted, often smaller than any real file, so a genuine
// start is given whole rather than cut to them.
func headOf(heads map[string][]byte, object string, n int64) []byte {
	body, ok := heads[object]
	if !ok {
		return testsupport.Sample(path.Ext(object))
	}
	if int64(len(body)) > n {
		body = body[:n]
	}
	return body
}

// browserFacingConfig is the shape a production deployment has to take: the
// browser reaches object storage through the site's own TLS origin, while this
// process talks to MinIO over the compose network.
func browserFacingConfig() Config {
	return Config{
		Endpoint:         "teamup.example.test",
		Secure:           true,
		InternalEndpoint: "minio:9000",
		InternalSecure:   false,
		AccessKey:        "an-access-key",
		SecretKey:        "a-secret-key-that-is-long-enough",
		Bucket:           "teamup-files",
	}
}

// uploadService wires a real presigning client to the test database. Presigning
// touches no network, so the only live dependency is Postgres for the access
// check.
func uploadService(t *testing.T, cfg Config) (*Service, *pgxpool.Pool) {
	t.Helper()
	pool := testsupport.DB(t)
	s := NewService(cfg)
	s.SetDB(pool)
	s.store = &fakeStore{size: 4}
	return s, pool
}

// chatUpload is an upload request a channel member is entitled to make.
func chatUpload(t *testing.T, pool *pgxpool.Pool, size int64) UploadRequest {
	t.Helper()
	org := testsupport.SeedOrg(t, pool)
	channel := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)
	return UploadRequest{
		OrgID:       org.ID.String(),
		UserID:      org.OwnerID.String(),
		Category:    "chat",
		RefID:       channel.String(),
		Filename:    "notes.pdf",
		ContentType: "application/pdf",
		Size:        size,
	}
}

// ── The network path a browser actually takes ─────────────────────────────

// The presigned URL is opened by the browser, not by this process. A Docker
// hostname or a plain-http URL on an https page is not reachable at all.
func TestUploadURLIsReachableFromABrowserOverTLS(t *testing.T) {
	svc, pool := uploadService(t, browserFacingConfig())
	req := chatUpload(t, pool, 1024)

	resp, err := svc.GenerateUploadURL(context.Background(), req)
	if err != nil {
		t.Fatalf("presign: %v", err)
	}
	u, err := url.Parse(resp.UploadURL)
	if err != nil {
		t.Fatalf("parse upload url: %v", err)
	}
	if u.Scheme != "https" {
		t.Errorf("scheme is %q; an https page blocks a plain-http upload as mixed content", u.Scheme)
	}
	if u.Host != "teamup.example.test" {
		t.Errorf("host is %q, want the browser-facing origin", u.Host)
	}
	if strings.Contains(resp.UploadURL, "minio:9000") {
		t.Errorf("the internal hostname leaked into a URL the browser has to resolve: %s", resp.UploadURL)
	}
	// Path-style addressing: nginx has to route on a stable prefix, and the
	// signature covers the path, so it must be <bucket>/<key> with no rewrite.
	wantPrefix := "/" + svc.bucketName + "/"
	if !strings.HasPrefix(u.Path, wantPrefix) {
		t.Errorf("path is %q, want path-style under %q", u.Path, wantPrefix)
	}
	if !strings.HasSuffix(u.Path, "notes.pdf") {
		t.Errorf("path is %q, want it to end in the object key", u.Path)
	}
}

// Object storage calls this process makes itself should stay on the internal
// network rather than hairpinning back through the public origin.
func TestObjectStorageCallsStayOnTheInternalNetwork(t *testing.T) {
	svc := NewService(browserFacingConfig())
	if svc.internal == nil {
		t.Fatal("no internal client was built")
	}
	if got := svc.internal.EndpointURL().String(); got != "http://minio:9000" {
		t.Errorf("internal endpoint is %q, want http://minio:9000", got)
	}
}

// With no internal endpoint configured there is only one address, and it has to
// be used for both.
func TestASingleEndpointServesBothSides(t *testing.T) {
	cfg := browserFacingConfig()
	cfg.InternalEndpoint = ""
	svc := NewService(cfg)
	if got := svc.internal.EndpointURL().String(); got != "https://teamup.example.test" {
		t.Errorf("internal endpoint is %q, want it to fall back to the public one", got)
	}
}

// ── The size limit ────────────────────────────────────────────────────────

// The declared size is the only chance to refuse a file before any bytes move:
// the PUT goes straight to object storage and never passes through this app.
func TestUploadOverTheLimitIsRefused(t *testing.T) {
	cfg := browserFacingConfig()
	cfg.MaxUploadBytes = 1 << 20
	svc, pool := uploadService(t, cfg)
	req := chatUpload(t, pool, (1<<20)+1)

	resp, err := svc.GenerateUploadURL(context.Background(), req)
	if err == nil {
		t.Fatalf("a file over the limit was handed an upload URL: %s", resp.UploadURL)
	}
	if !strings.Contains(err.Error(), "1 MB") {
		t.Errorf("the message must say what the limit is, got %q", err)
	}
}

func TestUploadAtTheLimitIsAllowed(t *testing.T) {
	cfg := browserFacingConfig()
	cfg.MaxUploadBytes = 1 << 20
	svc, pool := uploadService(t, cfg)
	req := chatUpload(t, pool, 1<<20)

	if _, err := svc.GenerateUploadURL(context.Background(), req); err != nil {
		t.Fatalf("a file exactly at the limit was refused: %v", err)
	}
}

// An unconfigured deployment still has to have a limit; "no limit" is how one
// employee fills the volume. The default ceiling is now well above what a
// single PUT carries, because multipart no longer needs it to be small — so
// the file this refuses has to be over the new default, not the old one.
func TestThereIsALimitEvenWhenNoneIsConfigured(t *testing.T) {
	svc, pool := uploadService(t, browserFacingConfig())
	req := chatUpload(t, pool, DefaultMaxUploadBytes+1)

	if resp, err := svc.GenerateUploadURL(context.Background(), req); err == nil {
		t.Fatalf("a file over the default ceiling was handed an upload URL: %s", resp.UploadURL)
	}
	if up, err := svc.InitiateMultipart(context.Background(), req); err == nil {
		t.Fatalf("a file over the default ceiling was given a multipart plan: %s", up.ObjectKey)
	}
}

// The ceiling has to be big enough for what the product is for — a screen
// recording — and small enough that one file is not the whole volume.
func TestTheDefaultCeilingHoldsAScreenRecording(t *testing.T) {
	if DefaultMaxUploadBytes < 2<<30 {
		t.Errorf("the default ceiling is %s; a 2 GB screen recording is the case multipart was built for",
			humanBytes(DefaultMaxUploadBytes))
	}
}

// The limit is worth nothing if the client can declare 1 byte and send five
// gigabytes. Signing the content length into the URL is what makes object
// storage itself refuse the oversized body.
func TestTheUploadURLPinsTheContentLength(t *testing.T) {
	svc, pool := uploadService(t, browserFacingConfig())
	req := chatUpload(t, pool, 4096)

	resp, err := svc.GenerateUploadURL(context.Background(), req)
	if err != nil {
		t.Fatalf("presign: %v", err)
	}
	u, err := url.Parse(resp.UploadURL)
	if err != nil {
		t.Fatalf("parse upload url: %v", err)
	}
	signed := u.Query().Get("X-Amz-SignedHeaders")
	if !strings.Contains(signed, "content-length") {
		t.Errorf("X-Amz-SignedHeaders is %q; without content-length the URL accepts a body of any size", signed)
	}
}

// Org isolation: the presign is an entitlement to write into a channel, so it
// must never be issued across an organization boundary.
func TestUploadURLIsNotIssuedForAnotherOrganizationsChannel(t *testing.T) {
	svc, pool := uploadService(t, browserFacingConfig())
	mine := testsupport.SeedOrg(t, pool)
	theirs := testsupport.SeedOrg(t, pool)
	theirChannel := testsupport.SeedChannel(t, pool, theirs, "theirs", theirs.OwnerID)

	resp, err := svc.GenerateUploadURL(context.Background(), UploadRequest{
		OrgID:    theirs.ID.String(),
		UserID:   mine.OwnerID.String(),
		Category: "chat",
		RefID:    theirChannel.String(),
		Filename: "notes.pdf",
		Size:     10,
	})
	if err == nil {
		t.Fatalf("an outsider was given a URL to write into another organization: %s", resp.UploadURL)
	}
}

// ── What actually gets stored ─────────────────────────────────────────────

// size_bytes is what quota and usage reporting are built on. Taking it from the
// request body records whatever the client felt like claiming.
func TestTheRecordedSizeComesFromStorageNotTheClient(t *testing.T) {
	svc, pool := uploadService(t, browserFacingConfig())
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	channel := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)
	key := "org-" + org.ID.String() + "/chat/" + channel.String() + "/20260101T000000Z-clip.mp4"

	svc.store = &fakeStore{size: 4096}

	att, err := svc.RecordAttachment(ctx, AttachmentRecord{
		OrgID: org.ID, UploadedBy: org.OwnerID,
		Category: "chat", RefID: channel.String(), ObjectKey: key,
		Filename: "clip.mp4", ContentType: "video/mp4",
		SizeBytes: 1, // the lie
	})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if att.SizeBytes != 4096 {
		t.Errorf("recorded %d bytes, want the 4096 that are actually stored", att.SizeBytes)
	}
}

// A row pointing at an object nobody ever uploaded is a broken attachment in
// the conversation for ever.
func TestRecordingAnObjectThatWasNeverUploadedIsRefused(t *testing.T) {
	svc, pool := uploadService(t, browserFacingConfig())
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	channel := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)
	key := "org-" + org.ID.String() + "/chat/" + channel.String() + "/20260101T000000Z-ghost.pdf"

	svc.store = &fakeStore{missing: true}

	if _, err := svc.RecordAttachment(ctx, AttachmentRecord{
		OrgID: org.ID, UploadedBy: org.OwnerID,
		Category: "chat", RefID: channel.String(), ObjectKey: key,
		Filename: "ghost.pdf", ContentType: "application/pdf", SizeBytes: 10,
	}); err == nil {
		t.Fatal("an attachment was recorded for an object that is not in storage")
	}
}

// ── Routes ────────────────────────────────────────────────────────────────

// The multipart pair that used to live here never worked: initiate handed back
// an ordinary single-PUT URL under a multipart-shaped contract, and complete
// recorded nothing at all. It was deleted for that reason. What replaced it is
// covered by multipart_test.go, which asserts the endpoints exist AND that
// completing writes a real attachment row measured from storage.

// The client cannot fail fast without knowing the limit.
func TestTheUploadLimitIsDiscoverable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	e := gin.New()
	RegisterRoutes(e.Group("/api"), nil)

	for _, r := range e.Routes() {
		if r.Method == "GET" && r.Path == "/api/files/limits" {
			return
		}
	}
	t.Error("no route tells the client what the upload limit is")
}
