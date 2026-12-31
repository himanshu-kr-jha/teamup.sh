package files

import (
	"context"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/gabriel-vasile/mimetype"
	"github.com/minio/minio-go/v7"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// SniffBytes is how much of a file's start is read to tell what it really is:
// every format shown in place says so well inside it.
const SniffBytes = 3072

// contentKind is what a file shown in place has to really be: the words a
// person reads for it, and the detected types that count as it.
type contentKind struct {
	label string
	types []string
}

// isoMedia is the ISO base media family (MP4, QuickTime, M4A, M4V, 3GP). Its
// members differ only by the brand in their first box, and phones and
// editors pick brands freely, so any of them stands for any other.
var isoMedia = []string{
	"video/mp4", "video/x-m4v", "audio/mp4", "audio/x-m4a",
	"video/quicktime", "video/3gpp", "video/3gpp2",
}

// oggMedia is anything in an Ogg container: Vorbis, Opus, Theora, FLAC.
var oggMedia = []string{"application/ogg", "audio/ogg", "video/ogg"}

func kind(label string, types ...[]string) contentKind {
	k := contentKind{label: label}
	for _, t := range types {
		k.types = append(k.types, t...)
	}
	return k
}

func only(types ...string) []string { return types }

// contentKinds is what each extension shown in place (inlineTypes) has to
// be. Strict across families, so a page, a script or a program named .png is
// refused; lenient inside one, where formats overlap and real files are
// labelled loosely (.mov holding an MP4, .ogg holding Opus).
var contentKinds = map[string]contentKind{
	".png":  kind("a PNG image", only("image/png", "image/apng")),
	".jpg":  kind("a JPEG image", only("image/jpeg")),
	".jpeg": kind("a JPEG image", only("image/jpeg")),
	".gif":  kind("a GIF image", only("image/gif")),
	".webp": kind("a WebP image", only("image/webp")),
	// An AVIF often carries the general HEIF brand first.
	".avif": kind("an AVIF image", only("image/avif", "image/heif", "image/heif-sequence")),
	".bmp":  kind("a BMP image", only("image/bmp")),

	".mp4": kind("an MP4 video", isoMedia),
	".m4v": kind("an M4V video", isoMedia),
	".mov": kind("a QuickTime video", isoMedia),
	// WebM is Matroska with a narrower name; recorders write either.
	".webm": kind("a WebM video", only("video/webm", "video/matroska")),
	".ogv":  kind("an Ogg video", oggMedia),

	".mp3":  kind("an MP3 audio file", only("audio/mpeg")),
	".m4a":  kind("an M4A audio file", isoMedia),
	".ogg":  kind("an Ogg audio file", oggMedia),
	".oga":  kind("an Ogg audio file", oggMedia),
	".opus": kind("an Opus audio file", oggMedia),
	".wav":  kind("a WAV audio file", only("audio/wav")),
	// Raw AAC is ADTS, often behind an ID3 tag (read as MP3), and AAC is just
	// as often kept in an M4A box.
	".aac":  kind("an AAC audio file", only("audio/aac", "audio/mpeg"), isoMedia),
	".flac": kind("a FLAC audio file", only("audio/flac")),

	".pdf": kind("a PDF document", only("application/pdf")),
}

// ContentKind is what a file named name would have to really be, in words
// ("a PNG image"), and whether it is checked at all: only the kinds shown in
// place are.
func ContentKind(name string) (string, bool) {
	k, ok := contentKinds[strings.ToLower(path.Ext(name))]
	return k.label, ok
}

// ContentMatches says whether head, the first bytes of a file (at least
// SniffBytes of them, or the whole file if shorter), is what a file named
// name has to be. A name whose kind is not shown in place always matches; an
// empty file of a kind that is never does.
func ContentMatches(name string, head []byte) bool {
	k, ok := contentKinds[strings.ToLower(path.Ext(name))]
	if !ok {
		return true
	}
	if len(head) == 0 {
		return false
	}
	detected := mimetype.Detect(head)
	for _, t := range k.types {
		if detected.Is(t) {
			return true
		}
	}
	return false
}

// MismatchError is the refusal of a file that is not what its name says, in
// words its sender reads: "holiday.png is not really a PNG image, so it was
// not sent." outcome is what did not happen to it: "sent", "added".
func MismatchError(name string, empty bool, outcome string) error {
	label, _ := ContentKind(name)
	return mismatch(name, label, empty, outcome)
}

// mismatch is MismatchError with the kind it is not given: what the file is
// served as, which a name somebody sent may not say.
func mismatch(name, label string, empty bool, outcome string) error {
	msg := fmt.Sprintf("%s is not really %s, so it was not %s.", name, label, outcome)
	if empty {
		msg = fmt.Sprintf("%s is empty, so it was not %s.", name, outcome)
	}
	return &apperrors.AppError{
		Code:    apperrors.CodeFileMismatch,
		Message: msg,
		Details: map[string]any{"filename": name},
	}
}

// VerifyContent checks that the object under key, size bytes long, really is
// what the name it is served under says, when that is a kind shown in place.
// The upload went straight from the browser to storage, so this is the first
// time the server can look: it reads only the first SniffBytes. A file that
// is not what it says is refused with CodeFileMismatch, naming it as name
// ("so it was not <outcome>"); the caller deletes it. A read that fails is
// CodeUnavailable, and the file is left for a retry.
func (s *Service) VerifyContent(ctx context.Context, key, name string, size int64, outcome string) error {
	// What a file is shown as is decided by its key (inlineType), so that is
	// what is checked; the name is only the words.
	label, checked := ContentKind(key)
	if !checked {
		return nil
	}
	if name == "" {
		name = path.Base(key)
	}
	if size <= 0 {
		return mismatch(name, label, true, outcome)
	}
	if s.store == nil {
		return apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	head, err := s.store.ReadHead(ctx, s.bucketName, key, min(size, SniffBytes))
	if err != nil {
		s.logger.Warn().Err(err).Str("object", key).Msg("could not read the start of an upload to check it")
		return apperrors.New(apperrors.CodeUnavailable, name+" could not be checked just now. Try again in a moment.")
	}
	if !ContentMatches(key, head) {
		s.logger.Warn().Str("event", "file_content_mismatch").Str("object", key).
			Str("detected", mimetype.Detect(head).String()).Msg("an upload is not what its name says")
		return mismatch(name, label, len(head) == 0, outcome)
	}
	return nil
}

// minioObjects is object storage as this package uses it: minio's client,
// with reading the start of an object.
type minioObjects struct{ *minio.Client }

// ReadHead reads the first n bytes of an object with one ranged GET.
func (m minioObjects) ReadHead(ctx context.Context, bucket, object string, n int64) ([]byte, error) {
	opts := minio.GetObjectOptions{}
	if err := opts.SetRange(0, n-1); err != nil {
		return nil, err
	}
	obj, err := m.GetObject(ctx, bucket, object, opts)
	if err != nil {
		return nil, err
	}
	defer func() { _ = obj.Close() }()
	return io.ReadAll(io.LimitReader(obj, n))
}

// singleCopyMax is the most one plain server-side copy takes (5 GiB).
const singleCopyMax = 5 << 30

// CopyStored copies an object inside the bucket: one plain copy up to the
// 5 GiB it takes, and past that ComposeObject, which copies in parts, so
// every upload's size works.
func (m minioObjects) CopyStored(ctx context.Context, bucket, src, dst string) error {
	info, err := m.StatObject(ctx, bucket, src, minio.StatObjectOptions{})
	if err != nil {
		return err
	}
	from := minio.CopySrcOptions{Bucket: bucket, Object: src}
	to := minio.CopyDestOptions{Bucket: bucket, Object: dst}
	if info.Size <= singleCopyMax {
		_, err = m.CopyObject(ctx, to, from)
		return err
	}
	_, err = m.ComposeObject(ctx, to, from)
	return err
}
