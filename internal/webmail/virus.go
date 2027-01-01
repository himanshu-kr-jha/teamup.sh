package webmail

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/virusscan"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Virus scanning in mail (spec, section 11): the composer scans each
// attachment as it is added, so the person hears at once which file carries
// what; everything sent passes clamav-milter in the engine, whose refusal is
// turned into words here.

// The sentences (.scratch/mail/stage-11-test-contract.md, "Fixed here").
const (
	// SentenceFileScannerDown refuses an attachment while clamd does not
	// answer.
	SentenceFileScannerDown = "TeamUp cannot check files for viruses right now, so it is not taking this file. Try again in a few minutes."
	// SentenceMailScannerDown refuses a send while the milter does not answer.
	SentenceMailScannerDown = "Not sent: TeamUp cannot check mail for viruses right now. Your message is in Drafts; try again in a few minutes."
	// sentenceNotWhole refuses a file that broke off on its way in.
	sentenceNotWhole = "The file did not arrive whole. Try again."
)

// DefaultSpools is how many attachments are copied aside for scanning at
// once; more wait their turn, so uploads at once never fill the disk or,
// on a tmpfs, the memory.
const DefaultSpools = 4

// SetScanner sets the virus scanner the composer's attachments go through;
// nil or virusscan.Off scans nothing, as a server without one.
func (s *Service) SetScanner(sc virusscan.Scanner) { s.scanner = sc }

// SetSpool sets where attachments are copied to be scanned
// (TEAMUP_SCAN_SPOOL_DIR; empty is the system's temporary directory) and how
// many at once (DefaultSpools when n is 0 or less).
func (s *Service) SetSpool(dir string, n int) {
	if n <= 0 {
		n = DefaultSpools
	}
	s.spoolDir = dir
	s.spools = make(chan struct{}, n)
}

// SetMilter says whether this server put clamav-milter in front of the
// engine (TEAMUP_CLAMAV_MILTER set): only then is the engine's "451 4.3.5"
// at DATA taken for the virus scanner, as Stalwart answers it for other
// temporary failures too.
func (s *Service) SetMilter(on bool) { s.milterOn = on }

func (s *Service) scanning() bool { return s.scanner != nil && virusscan.Enabled(s.scanner) }

// InfectedFile refuses a file the scanner found sig in.
func InfectedFile(name, sig string) error {
	return &apperrors.AppError{
		Code:    apperrors.CodeInfected,
		Message: fmt.Sprintf("%s carries a virus (%s) and was not added.", name, sig),
		Details: map[string]any{"filename": name, "signature": sig},
	}
}

// scannerDown refuses a file while the scanner does not answer.
func scannerDown(name string) error {
	return &apperrors.AppError{Code: apperrors.CodeScannerUnavailable, Message: SentenceFileScannerDown, Details: map[string]any{"filename": name}}
}

// spooled is an attachment copied aside, holding one of the spool places
// until it is closed.
type spooled struct {
	*virusscan.Spooled
	release func()
}

func (sp *spooled) Close() error {
	err := sp.Spooled.Close()
	sp.release()
	return err
}

// spool copies an attachment to a local file (virusscan.Spool) in the spool
// directory, at most limit bytes, once a spool place is free, so the scanner
// reads it at its own pace rather than the person's connection's or the
// bucket's: too much is AttachmentsTooBig, a source that broke off is said so.
func (s *Service) spool(ctx context.Context, r io.Reader, name string, limit int64) (*spooled, error) {
	select {
	case s.spools <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	release := func() { <-s.spools }
	sp, err := virusscan.Spool(s.spoolDir, r, limit)
	switch {
	case err == nil:
		return &spooled{Spooled: sp, release: release}, nil
	case errors.Is(err, virusscan.ErrTooLarge):
		release()
		return nil, AttachmentsTooBig(limit, name)
	case errors.Is(err, virusscan.ErrUnreadable):
		release()
		return nil, apperrors.New(apperrors.CodeBadRequest, sentenceNotWhole)
	}
	release()
	return nil, fmt.Errorf("webmail: keep the attachment to scan it: %w", err)
}

// scanSpooled scans the spooled copy of an attachment called name and
// leaves it at its start again: nil for clean, InfectedFile (counted as a
// block from the composer) or scannerDown.
func (s *Service) scanSpooled(ctx context.Context, orgID uuid.UUID, name string, f *spooled) error {
	v, err := s.scanner.Scan(ctx, f, f.Size())
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			// The person went away: nobody to answer, and not the scanner's fault.
			return err
		}
		if errors.Is(err, virusscan.ErrUnavailable) && !errors.Is(err, virusscan.ErrTooLarge) && !errors.Is(err, virusscan.ErrUnreadable) {
			s.logger.Warn().Err(err).Msg("mail: the virus scanner did not answer for an attachment")
			return scannerDown(name)
		}
		return fmt.Errorf("webmail: scan an attachment: %w", err)
	}
	if v.Infected() {
		if err := virusscan.RecordBlock(context.WithoutCancel(ctx), s.db, orgID, virusscan.SourceCompose, v.Signature); err != nil {
			s.logger.Warn().Err(err).Msg("mail: could not count a blocked attachment")
		}
		return InfectedFile(name, v.Signature)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("webmail: read the attachment again: %w", err)
	}
	return nil
}

// refusedAtData reads the milter's refusal out of EmailSubmission/set's
// forbiddenToSend: "Server rejected DATA: 550 5.7.1 Message refused: it
// carries a virus (<name>)." or, with the milter unreachable or clamd behind
// it not answering, "Server rejected DATA: 451 4.3.5 ..." (spec V-27).
var (
	virusAtData = regexp.MustCompile(`^Server rejected DATA: 550 5\.7\.1 Message refused: it carries a virus \((.+)\)\.?$`)
	downAtData  = "Server rejected DATA: 451 4.3.5"
)

// sendRefusal turns the engine's refusal of a submission into the words
// the composer shows, when it was the virus scanner's; nil otherwise.
// attachments are the message's, to name the one carrying the virus.
func (s *Service) sendRefusal(ctx context.Context, w *author, attachments []mailhost.BodyPart, me *mailhost.MethodError) error {
	if me == nil || me.Type != "forbiddenToSend" {
		return nil
	}
	desc := strings.TrimSpace(me.Description)
	if s.milterOn && strings.HasPrefix(desc, downAtData) {
		return &apperrors.AppError{Code: apperrors.CodeScannerUnavailable, Message: SentenceMailScannerDown}
	}
	m := virusAtData.FindStringSubmatch(desc)
	if m == nil {
		return nil
	}
	sig := m[1]
	if name := s.infectedAttachment(ctx, w, attachments); name != "" {
		return &apperrors.AppError{
			Code:    apperrors.CodeInfected,
			Message: fmt.Sprintf("Not sent: %s carries a virus (%s).", name, sig),
			Details: map[string]any{"filename": name, "signature": sig},
		}
	}
	return &apperrors.AppError{
		Code:    apperrors.CodeInfected,
		Message: fmt.Sprintf("Not sent: this message carries a virus (%s).", sig),
		Details: map[string]any{"signature": sig},
	}
}

// infectedAttachment names the attachment the milter refused a message
// for: the one the scanner finds a virus in, or "" when it finds none (the
// virus is in the message's own text) or cannot tell.
func (s *Service) infectedAttachment(ctx context.Context, w *author, attachments []mailhost.BodyPart) string {
	if !s.scanning() {
		return ""
	}
	for _, p := range attachments {
		if s.blobInfected(ctx, w, p) {
			return attachmentName(p)
		}
	}
	return ""
}

func (s *Service) blobInfected(ctx context.Context, w *author, p mailhost.BodyPart) bool {
	b, err := s.engine.Download(ctx, w.opened.EngineID, p.BlobID, attachmentName(p), p.Type)
	if err != nil {
		return false
	}
	sp, err := s.spool(ctx, b.Body, attachmentName(p), mailhost.MaxUploadBytes)
	_ = b.Body.Close()
	if err != nil {
		return false
	}
	defer func() { _ = sp.Close() }()
	v, err := s.scanner.Scan(ctx, sp, sp.Size())
	return err == nil && v.Infected()
}
