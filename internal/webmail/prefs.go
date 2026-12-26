package webmail

import (
	"context"
	"errors"
	"net/mail"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/mailbox"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// A person's own choices about mail: which new mail notifies them, and the
// senders whose pictures always show.

// Notification levels (Settings, Notifications, Mail).
const (
	LevelAll    = "all"
	LevelInside = "inside"
	LevelNone   = "none"
)

// maxTrusted bounds one person's trusted senders.
const maxTrusted = 1000

// Prefs is GET and PUT /api/mail/prefs.
type Prefs struct {
	Level          string   `json:"level"`
	TrustedSenders []string `json:"trustedSenders"`
	// Signature is the person's plain text signature, kept on their
	// mailbox's identities in the engine; "" while the engine is away.
	Signature string `json:"signature"`
}

// PrefsChange is what PUT /api/mail/prefs changes: each field left out stays.
// TrustSender adds one sender; TrustedSenders replaces them all.
type PrefsChange struct {
	Level          *string   `json:"level"`
	TrustedSenders *[]string `json:"trustedSenders"`
	TrustSender    *string   `json:"trustSender"`
	Signature      *string   `json:"signature"`
}

// needsMailbox is a person with no mailbox to set mail choices for.
func (s *Service) needsMailbox(ctx context.Context, orgID, userID uuid.UUID) error {
	opened, err := s.boxes.Openable(ctx, orgID, userID, mailbox.PurposeRead)
	if err != nil {
		return err
	}
	if len(ownOrShared(opened)) == 0 {
		return apperrors.New(apperrors.CodeNotFound, mailbox.SentenceNoMailbox)
	}
	return nil
}

// ownOrShared is the caller's own mailbox and the shared inboxes of a list,
// leaving out somebody else's mailbox opened for audited access or left to
// them.
func ownOrShared(list []*mailbox.Opened) []*mailbox.Opened {
	out := make([]*mailbox.Opened, 0, len(list))
	for _, o := range list {
		if o.Kind == mailbox.KindPersonal || o.Kind == mailbox.KindShared {
			out = append(out, o)
		}
	}
	return out
}

// level is a person's notification level; "inside" until they choose.
func (s *Service) level(ctx context.Context, userID uuid.UUID) (string, error) {
	var l string
	err := s.db.QueryRow(ctx, `SELECT level FROM mail_notify_prefs WHERE user_id = $1`, userID).Scan(&l)
	if errors.Is(err, pgx.ErrNoRows) {
		return LevelInside, nil
	}
	return l, err
}

func (s *Service) trustedSenders(ctx context.Context, userID uuid.UUID) (map[string]bool, error) {
	rows, err := s.db.Query(ctx, `SELECT address FROM mail_trusted_senders WHERE user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out[a] = true
	}
	return out, rows.Err()
}

// GetPrefs is the person's mail choices.
func (s *Service) GetPrefs(ctx context.Context, orgID, userID uuid.UUID) (*Prefs, error) {
	if err := s.needsMailbox(ctx, orgID, userID); err != nil {
		return nil, err
	}
	l, err := s.level(ctx, userID)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, `SELECT address FROM mail_trusted_senders WHERE user_id = $1 ORDER BY address`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &Prefs{Level: l, TrustedSenders: []string{}}
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out.TrustedSenders = append(out.TrustedSenders, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// The other choices are TeamUp's own, and still answer while the engine
	// that keeps the signature is away.
	if sig, err := s.GetSignature(ctx, orgID, userID); err == nil {
		out.Signature = sig.Signature
	} else {
		s.logger.Warn().Err(err).Msg("mail: could not read a signature from the engine")
	}
	return out, nil
}

func sender(raw string) (string, error) {
	a, err := mail.ParseAddress(strings.TrimSpace(raw))
	if err != nil {
		return "", apperrors.New(apperrors.CodeBadRequest, "That is not an email address.")
	}
	return strings.ToLower(a.Address), nil
}

// SetPrefs changes the person's mail choices.
func (s *Service) SetPrefs(ctx context.Context, orgID, userID uuid.UUID, c PrefsChange) (*Prefs, error) {
	if err := s.needsMailbox(ctx, orgID, userID); err != nil {
		return nil, err
	}
	if c.Level != nil && *c.Level != LevelAll && *c.Level != LevelInside && *c.Level != LevelNone {
		return nil, apperrors.New(apperrors.CodeBadRequest, SentenceBadLevel)
	}
	var replace []string
	if c.TrustedSenders != nil {
		if len(*c.TrustedSenders) > maxTrusted {
			return nil, apperrors.New(apperrors.CodeBadRequest, SentenceTooManyTrusted)
		}
		for _, raw := range *c.TrustedSenders {
			a, err := sender(raw)
			if err != nil {
				return nil, err
			}
			replace = append(replace, a)
		}
	}
	var trust string
	if c.TrustSender != nil {
		a, err := sender(*c.TrustSender)
		if err != nil {
			return nil, err
		}
		trust = a
	}
	if c.Signature != nil {
		if _, err := s.SetSignature(ctx, orgID, userID, *c.Signature); err != nil {
			return nil, err
		}
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if c.Level != nil {
		if _, err := tx.Exec(ctx, `
			INSERT INTO mail_notify_prefs (user_id, org_id, level) VALUES ($1, $2, $3)
			ON CONFLICT (user_id) DO UPDATE SET level = EXCLUDED.level, updated_at = NOW()`, userID, orgID, *c.Level); err != nil {
			return nil, err
		}
	}
	if c.TrustedSenders != nil {
		if _, err := tx.Exec(ctx, `DELETE FROM mail_trusted_senders WHERE user_id = $1`, userID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO mail_trusted_senders (user_id, address) SELECT $1, unnest($2::text[]) ON CONFLICT DO NOTHING`, userID, replace); err != nil {
			return nil, err
		}
	}
	if trust != "" {
		var n int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM mail_trusted_senders WHERE user_id = $1 AND address <> $2`, userID, trust).Scan(&n); err != nil {
			return nil, err
		}
		if n >= maxTrusted {
			return nil, apperrors.New(apperrors.CodeBadRequest, SentenceTooManyTrusted)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO mail_trusted_senders (user_id, address) VALUES ($1, $2) ON CONFLICT DO NOTHING`, userID, trust); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.GetPrefs(ctx, orgID, userID)
}
