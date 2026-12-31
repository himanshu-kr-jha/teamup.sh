package files

// Virus scanning of stored files (.scratch/mail/spec.md, section 11, "Files:
// after the bytes land, before anybody else can reach them"). Every path that
// finishes an upload already calls one check after the bytes are in the
// bucket and before a row anybody else can see is written; CheckStored is
// that check: the content, then viruses.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/minio/minio-go/v7"

	"github.com/teamup/teamup/internal/virusscan"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// DefaultVirusScanMaxBytes is the largest file sent to the scanner (owner
// decision 4 of 31 December 2026); a larger one is stored marked too_large.
const DefaultVirusScanMaxBytes int64 = 256 << 20

// The sources a blocked item is counted under (virus_blocks.source) for the
// paths this package and its callers finish.
const (
	BlockChat    = "chat"
	BlockTasks   = "tasks"
	BlockMeeting = "meeting"
	BlockDrive   = "drive"
	BlockPicture = "picture"
)

// ScannerUnavailableSentence is the refusal of a file while the scanner does
// not answer.
const ScannerUnavailableSentence = "TeamUp cannot check files for viruses right now, so it is not taking this file. Try again in a few minutes."

// InfectedError is the refusal of a file the scanner found a virus in, named
// as name.
func InfectedError(name, signature string) error {
	return &apperrors.AppError{
		Code:    apperrors.CodeInfected,
		Message: fmt.Sprintf("%s carries a virus (%s) and was not added.", name, signature),
		Details: map[string]any{"filename": name, "signature": signature},
	}
}

// ScannerUnavailableError is the refusal of a file named name while the
// scanner does not answer.
func ScannerUnavailableError(name string) error {
	return &apperrors.AppError{
		Code:    apperrors.CodeScannerUnavailable,
		Message: ScannerUnavailableSentence,
		Details: map[string]any{"filename": name},
	}
}

// Refused says a stored file was refused and is not to be kept: not what
// its name says, carrying a virus, or not readable whole to be scanned. Its
// bytes go, with its upload record.
func Refused(err error) bool {
	return apperrors.IsCode(err, apperrors.CodeFileMismatch) || apperrors.IsCode(err, apperrors.CodeInfected) ||
		errors.Is(err, virusscan.ErrUnreadable)
}

// SetScanner is the virus scanner stored files pass, and the largest file
// sent to it (TEAMUP_VIRUS_SCAN_MAX_BYTES; 0 is DefaultVirusScanMaxBytes).
// Without one, files are stored marked off, as on a server with no scanner.
func (s *Service) SetScanner(scanner virusscan.Scanner, maxBytes int64) {
	if maxBytes <= 0 {
		maxBytes = DefaultVirusScanMaxBytes
	}
	s.scanner, s.scanMaxBytes = scanner, maxBytes
}

// Scanner is the virus scanner files pass, virusscan.Off when there is none.
func (s *Service) Scanner() virusscan.Scanner {
	if s.scanner == nil {
		return virusscan.Off
	}
	return s.scanner
}

func (s *Service) scanLimit() int64 {
	if s.scanMaxBytes <= 0 {
		return DefaultVirusScanMaxBytes
	}
	return s.scanMaxBytes
}

// Stored is a file whose bytes are in the bucket and that nobody else can
// reach yet, as CheckStored is asked about it.
type Stored struct {
	// OrgID is whose file it is, for the count of what was blocked.
	OrgID uuid.UUID
	// Key is where the bytes were put: the staging key a browser may hold a
	// presigned URL for. It decides what the file is shown as.
	Key string
	// Name is the file's name in the words: "<name> carries a virus".
	Name string
	// Size is how many bytes storage holds under Key.
	Size int64
	// Outcome is what does not happen to a file that is not what its name
	// says: "sent", "added", "saved".
	Outcome string
	// Source is what a blocked file is counted under: BlockChat and the rest.
	Source string
	// Copy is a file copied from one already stored, under a key no browser
	// ever had a URL for: it keeps that file's Mark and is not scanned again
	// (owner decision 3 of 31 December 2026).
	Copy bool
	Mark *string
}

// Checked is a file CheckStored let through: the key to record, which no
// browser ever had a URL for, and its scan mark.
type Checked struct {
	Key  string
	Mark *string
}

// CheckStored is the one check every upload passes once its bytes are in
// the bucket and before anybody else can reach them.
//
// A presigned PUT stays valid for its whole life and signs only the length,
// so whoever was given one can put other bytes of the same length under the
// staging key at any time, after any check of it. So the staging key is
// never what is recorded: CheckStored copies it, inside the bucket, to a key
// of its own that nobody was ever given a URL for, and checks that copy:
// its size is the one measured, a file shown in place really is what its
// name says (VerifyContent), and it carries no virus. The caller records
// Checked.Key and deletes the staging key once its record is written.
//
// The mark is clean, too_large (not sent to the scanner for its size), off
// (no scanner on this server), or for a copy the mark of what it copies,
// NULL for a file from before stage 11.
//
// A refused file (Refused: CodeFileMismatch, CodeInfected, ErrUnreadable) is
// the caller's to throw away with its staging key and record; its checked
// copy is deleted here, and an infected one counted in virus_blocks. A
// moment's trouble (Retryable: the scanner or storage not answering) deletes
// only the copy, and the staging key stays for the same completion again.
func (s *Service) CheckStored(ctx context.Context, f Stored) (Checked, error) {
	if f.Copy {
		if err := s.VerifyContent(ctx, f.Key, f.Name, f.Size, f.Outcome); err != nil {
			return Checked{}, err
		}
		return Checked{Key: f.Key, Mark: f.Mark}, nil
	}
	name := f.Name
	if name == "" {
		name = path.Base(f.Key)
	}
	if s.store == nil {
		return Checked{}, apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	final := checkedKey(f.Key)
	if err := s.store.CopyStored(ctx, s.bucketName, f.Key, final); err != nil {
		s.logger.Warn().Err(err).Str("object", f.Key).Msg("could not copy an upload to check it")
		return Checked{}, storageTrouble(name)
	}
	mark, err := s.checkCopy(ctx, f, final, name)
	if err != nil {
		s.removeObject(context.WithoutCancel(ctx), final)
		return Checked{}, err
	}
	return Checked{Key: final, Mark: mark}, nil
}

// checkCopy checks the copy at key of the upload f, as CheckStored says.
func (s *Service) checkCopy(ctx context.Context, f Stored, key, name string) (*string, error) {
	info, err := s.store.StatObject(ctx, s.bucketName, key, minio.StatObjectOptions{})
	if err != nil {
		s.logger.Warn().Err(err).Str("object", key).Msg("could not measure the copy of an upload")
		return nil, storageTrouble(name)
	}
	if info.Size != f.Size {
		// Other bytes were put under the staging key after it was measured.
		s.logger.Warn().Int64("measured", f.Size).Int64("copied", info.Size).Str("object", f.Key).
			Msg("an upload changed size between its measure and its copy")
		return nil, UnreadableError(name, fmt.Errorf("%w: %d bytes measured, %d copied", virusscan.ErrUnreadable, f.Size, info.Size))
	}
	if err := s.VerifyContent(ctx, key, name, f.Size, f.Outcome); err != nil {
		return nil, err
	}
	scanner := s.Scanner()
	if !virusscan.Enabled(scanner) {
		return mark(virusscan.MarkOff), nil
	}
	if f.Size > s.scanLimit() {
		return mark(virusscan.MarkTooLarge), nil
	}
	body, err := s.OpenStored(ctx, key)
	if err != nil {
		s.logger.Warn().Err(err).Str("object", key).Msg("could not read an upload to scan it")
		return nil, storageTrouble(name)
	}
	defer func() { _ = body.Close() }()
	// The object is read from storage on the internal network, a local and
	// fast source, so no spool is needed before the scan takes its turn.
	verdict, err := scanner.Scan(ctx, body, f.Size)
	if err != nil {
		return s.scanFailed(ctx, key, name, err)
	}
	if verdict.Infected() {
		s.logger.Warn().Str("event", "file_infected").Str("object", f.Key).
			Str("signature", verdict.Signature).Msg("an upload carries a virus; its bytes are deleted")
		s.removeObject(context.WithoutCancel(ctx), f.Key)
		if s.db != nil {
			if err := RecordBlock(context.WithoutCancel(ctx), s.db, f.OrgID, f.Source, verdict.Signature); err != nil {
				s.logger.Warn().Err(err).Msg("could not count a blocked upload")
			}
		}
		return nil, InfectedError(name, verdict.Signature)
	}
	if m := verdict.Mark(); m != "" {
		return mark(m), nil
	}
	// Neither clean nor infected nor unscanned is a scanner this package
	// does not understand: not clean.
	return nil, ScannerUnavailableError(name)
}

// checkedKey is where a checked copy of the upload at staging is kept: the
// same folder and name, after a random part of its own, so the copy is shown
// as the upload would be, and nobody was ever given a URL to write there.
func checkedKey(staging string) string {
	dir, base := path.Split(staging)
	return dir + strings.ReplaceAll(uuid.NewString(), "-", "")[:20] + "-" + base
}

// storageTrouble is a file that could not be read from storage just now to
// check it: nothing was decided about it, and it stays for another try. It
// carries the scanner's code, so the page asks for the same completion
// again as it does while the scanner is down, with words of its own.
func storageTrouble(name string) error {
	return &apperrors.AppError{
		Code:    apperrors.CodeScannerUnavailable,
		Message: name + " could not be checked just now. Try again in a moment.",
		Details: map[string]any{"filename": name},
	}
}

// scanFailed answers a scan that gave no verdict, by why; none of them is
// clean.
//   - The caller's own cancellation or deadline is that, not the scanner.
//   - More than clamd takes is stored too_large, as a file over the limit is
//     (owner decision 1 of 31 December 2026); the limit is checked first, and
//     configuration refuses a limit above clamd's, so this is a clamd set
//     wrongly.
//   - The copy, already measured at its size, not read whole is storage
//     trouble: retried, with the words for it, not the scanner's.
//   - Anything else is the scanner not answering: 503 with the sentence.
func (s *Service) scanFailed(ctx context.Context, key, name string, err error) (*string, error) {
	switch {
	case ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)):
		return nil, fmt.Errorf("scan %s: %w", key, err)
	case errors.Is(err, virusscan.ErrTooLarge):
		s.logger.Warn().Str("object", key).Msg("clamd took less of an upload than TEAMUP_VIRUS_SCAN_MAX_BYTES; it is stored too_large")
		return mark(virusscan.MarkTooLarge), nil
	case errors.Is(err, virusscan.ErrUnreadable):
		s.logger.Warn().Err(err).Str("object", key).Msg("could not read an upload whole to scan it")
		return nil, storageTrouble(name)
	}
	s.logger.Warn().Err(err).Str("object", key).Msg("the virus scanner did not answer for an upload")
	return nil, ScannerUnavailableError(name)
}

// UnreadableError is a file whose bytes were not the ones measured: nothing
// was scanned, nothing of it is kept, and it is to be uploaded again.
func UnreadableError(name string, cause error) error {
	return &apperrors.AppError{
		Code:    apperrors.CodeBadRequest,
		Message: "The file could not be read. Try uploading it again.",
		Details: map[string]any{"filename": name},
		Cause:   cause,
	}
}

// Retryable is a file refused for a moment's trouble, whose staging bytes
// and upload record stay for the same completion again: the scanner not
// answering, storage not answering, or the request itself going away.
func Retryable(err error) bool {
	return apperrors.IsCode(err, apperrors.CodeScannerUnavailable) || apperrors.IsCode(err, apperrors.CodeUnavailable) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func mark(m string) *string { return &m }

// Execer is what RecordBlock writes with: a pool, a connection or a
// transaction.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// RecordBlock counts one blocked item of the organization's, by where it came
// from and the signature found (empty when not known). It holds no name, key
// or person (.scratch/mail/spec.md, section 11, "Data model").
func RecordBlock(ctx context.Context, db Execer, orgID uuid.UUID, source, signature string) error {
	var org *uuid.UUID
	if orgID != uuid.Nil {
		org = &orgID
	}
	var sig *string
	if signature != "" {
		if len(signature) > 200 {
			signature = signature[:200]
		}
		sig = &signature
	}
	if _, err := db.Exec(ctx, `INSERT INTO virus_blocks (org_id, source, signature) VALUES ($1, $2, $3)`, org, source, sig); err != nil {
		return fmt.Errorf("count a blocked item: %w", err)
	}
	return nil
}

// ScanBody scans a body Go holds whole, such as a picture, before anything
// is decoded or saved (.scratch/mail/spec.md, section 11, "Pictures"). A
// body carrying a virus is CodeInfected, named as name, and counted under
// source for the organization; a scanner that does not answer is
// CodeScannerUnavailable. With no scanner it passes.
func ScanBody(ctx context.Context, scanner virusscan.Scanner, db Execer, orgID uuid.UUID, source, name string, body []byte) error {
	if scanner == nil || !virusscan.Enabled(scanner) {
		return nil
	}
	verdict, err := scanner.Scan(ctx, bytes.NewReader(body), int64(len(body)))
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
			return fmt.Errorf("scan a picture: %w", err)
		case errors.Is(err, virusscan.ErrUnreadable):
			return UnreadableError(name, err)
		case errors.Is(err, virusscan.ErrTooLarge):
			// A body Go holds whole is small (a picture is at most 2 MB), so
			// one clamd will not take is refused for its size, never kept
			// unscanned.
			return apperrors.New(apperrors.CodeValidation, name+" is too large to check for viruses.")
		}
		return ScannerUnavailableError(name)
	}
	if verdict.Infected() {
		if db != nil {
			_ = RecordBlock(context.WithoutCancel(ctx), db, orgID, source, verdict.Signature)
		}
		return InfectedError(name, verdict.Signature)
	}
	if !verdict.Clean {
		return ScannerUnavailableError(name)
	}
	return nil
}
