// Package saved keeps what each person saved for later and what they pinned
// to the top of their sidebar (owner decisions of 2 January 2027).
//
// Both are private: every query is bounded by the caller's organization and
// their own id, so somebody else's entry, in the organization or out of it,
// is simply not there. Access to the thing itself is checked again whenever
// the list is read, because what somebody could open when they saved it (a
// conversation they have since left, a task since deleted) may be closed to
// them now, and a list must never show what its reader may not open.
package saved

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	apperrors "github.com/teamup/teamup/pkg/errors"
	"github.com/teamup/teamup/pkg/protocol"
)

// KindReminder is the Activity item a due "remind me" raises.
const KindReminder = "saved.reminder"

// Kinds of thing that can be saved for later.
var savedKinds = map[string]bool{"message": true, "task": true, "file": true, "email": true}

// MaxSaved bounds one person's list: far more than anybody keeps, and a list
// the access re-check can read in one go.
const MaxSaved = 500

// Live is what the thing is called now and where it is, as the list shows it.
type Live struct {
	Label string
	Where string
	// Place, when set, is where the thing opens as its owner knows it (the
	// conversation a message is in), kept in place of what the caller sent.
	Place string
	// Extra is added to the Activity item a reminder raises, so it opens the
	// thing (channelId and messageId for a message, and so on).
	Extra map[string]any
}

// Checker says whether a person may open one saved thing, and what it is
// called now. A nil Live, with no error, is "not for them".
type Checker interface {
	Check(ctx context.Context, orgID, userID uuid.UUID, itemID, place string) (*Live, error)
}

// CheckerFunc makes a function a Checker.
type CheckerFunc func(ctx context.Context, orgID, userID uuid.UUID, itemID, place string) (*Live, error)

func (f CheckerFunc) Check(ctx context.Context, orgID, userID uuid.UUID, itemID, place string) (*Live, error) {
	return f(ctx, orgID, userID, itemID, place)
}

// Notifier raises an Activity item.
type Notifier interface {
	Notify(ctx context.Context, orgID, userID uuid.UUID, kind, title, body string, data map[string]any) error
}

// Broadcaster reaches every session a person has open.
type Broadcaster interface {
	BroadcastToUser(userID string, msg *protocol.Message)
}

type Service struct {
	db          *pgxpool.Pool
	logger      zerolog.Logger
	notifier    Notifier
	broadcaster Broadcaster
	checkers    map[string]Checker
}

func NewService(db *pgxpool.Pool) *Service {
	s := &Service{db: db, logger: zerolog.Nop()}
	s.checkers = map[string]Checker{
		"message": CheckerFunc(s.checkMessage),
		"task":    CheckerFunc(s.checkTask),
	}
	return s
}

func (s *Service) SetLogger(l zerolog.Logger) {
	s.logger = l.With().Str("component", "saved").Logger()
}
func (s *Service) SetNotifier(n Notifier)       { s.notifier = n }
func (s *Service) SetBroadcaster(b Broadcaster) { s.broadcaster = b }

// SetChecker wires the check for a kind another package owns: a Drive file,
// an email. Without one nothing of that kind can be saved or listed.
func (s *Service) SetChecker(kind string, c Checker) { s.checkers[kind] = c }

// Item is one saved thing, as its owner's list shows it.
type Item struct {
	ID        uuid.UUID  `json:"id"`
	Kind      string     `json:"kind"`
	ItemID    string     `json:"itemId"`
	Place     string     `json:"place,omitempty"`
	Label     string     `json:"label"`
	Where     string     `json:"where,omitempty"`
	RemindAt  *time.Time `json:"remindAt"`
	CreatedAt time.Time  `json:"createdAt"`
}

// SaveInput is what the web app sends to save something.
type SaveInput struct {
	Kind     string     `json:"kind"`
	ItemID   string     `json:"itemId"`
	Place    string     `json:"place"`
	Label    string     `json:"label"`
	RemindAt *time.Time `json:"remindAt"`
}

var errNotFound = apperrors.New(apperrors.CodeNotFound, "that is not there, or it is not yours to open")

func (s *Service) check(ctx context.Context, orgID, userID uuid.UUID, kind, itemID, place string) (*Live, error) {
	c := s.checkers[kind]
	if c == nil {
		return nil, nil
	}
	return c.Check(ctx, orgID, userID, itemID, place)
}

// clip shortens text to n characters, on one line.
func clip(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= n {
		return text
	}
	r := []rune(text)
	return string(r[:n-1]) + "\u2026"
}

// Save puts something on the caller's list, or returns the entry already
// there. created says which.
func (s *Service) Save(ctx context.Context, orgID, userID uuid.UUID, in SaveInput) (*Item, bool, error) {
	in.Kind = strings.TrimSpace(in.Kind)
	in.ItemID = strings.TrimSpace(in.ItemID)
	if !savedKinds[in.Kind] {
		return nil, false, apperrors.New(apperrors.CodeBadRequest, "only a message, a task, a file or an email can be saved for later")
	}
	if in.ItemID == "" || len(in.ItemID) > 200 || len(in.Place) > 200 {
		return nil, false, apperrors.New(apperrors.CodeBadRequest, "say which item to save")
	}
	live, err := s.check(ctx, orgID, userID, in.Kind, in.ItemID, in.Place)
	if err != nil {
		return nil, false, err
	}
	if live == nil {
		return nil, false, errNotFound
	}
	if live.Place != "" {
		in.Place = live.Place
	}
	label := clip(in.Label, 300)
	if live.Label != "" {
		label = clip(live.Label, 300)
	}

	var count int
	if err := s.db.QueryRow(ctx, `SELECT COUNT(*) FROM saved_items WHERE org_id = $1 AND user_id = $2`, orgID, userID).Scan(&count); err != nil {
		return nil, false, fmt.Errorf("count saved: %w", err)
	}

	it := &Item{Kind: in.Kind, ItemID: in.ItemID, Place: in.Place, Where: live.Where}
	var created bool
	err = s.db.QueryRow(ctx, `
		WITH ins AS (
			INSERT INTO saved_items (org_id, user_id, kind, item_id, place, label, remind_at)
			SELECT $1, $2, $3, $4, $5, $6, $7 WHERE $8
			ON CONFLICT (user_id, kind, item_id) DO NOTHING
			RETURNING id, label, remind_at, created_at, true AS created
		)
		SELECT id, label, remind_at, created_at, created FROM ins
		UNION ALL
		SELECT id, label, CASE WHEN reminded_at IS NULL THEN remind_at END, created_at, false FROM saved_items
		WHERE user_id = $2 AND org_id = $1 AND kind = $3 AND item_id = $4 AND NOT EXISTS (SELECT 1 FROM ins)
	`, orgID, userID, in.Kind, in.ItemID, in.Place, label, in.RemindAt, count < MaxSaved).
		Scan(&it.ID, &it.Label, &it.RemindAt, &it.CreatedAt, &created)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, apperrors.New(apperrors.CodeValidation, fmt.Sprintf("you can keep at most %d saved items: remove some first", MaxSaved))
	}
	if err != nil {
		return nil, false, fmt.Errorf("save: %w", err)
	}
	if created {
		s.changed(userID, protocol.TypeSavedChanged)
	}
	return it, created, nil
}

// List is the caller's saved items, newest first, leaving out anything they
// can no longer open.
func (s *Service) List(ctx context.Context, orgID, userID uuid.UUID) ([]Item, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, kind, item_id, place, label,
		       CASE WHEN reminded_at IS NULL THEN remind_at END, created_at
		FROM saved_items WHERE org_id = $1 AND user_id = $2
		ORDER BY created_at DESC, id LIMIT $3`, orgID, userID, MaxSaved)
	if err != nil {
		return nil, fmt.Errorf("list saved: %w", err)
	}
	var all []Item
	for rows.Next() {
		var it Item
		if err := rows.Scan(&it.ID, &it.Kind, &it.ItemID, &it.Place, &it.Label, &it.RemindAt, &it.CreatedAt); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan saved: %w", err)
		}
		all = append(all, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list saved: %w", err)
	}

	out := make([]Item, 0, len(all))
	for _, it := range all {
		live, err := s.check(ctx, orgID, userID, it.Kind, it.ItemID, it.Place)
		if err != nil {
			// One thing that could not be checked is left out, not the list.
			s.logger.Warn().Err(err).Str("kind", it.Kind).Msg("could not check a saved item")
			continue
		}
		if live == nil {
			continue
		}
		if live.Label != "" {
			it.Label = clip(live.Label, 300)
		}
		it.Where = live.Where
		if live.Place != "" {
			it.Place = live.Place
		}
		out = append(out, it)
	}
	return out, nil
}

// SetReminder sets or clears when the caller is reminded of a saved item. A
// new time is a new reminder, even for one that already went off.
func (s *Service) SetReminder(ctx context.Context, orgID, userID, id uuid.UUID, at *time.Time) (*Item, error) {
	it := Item{ID: id}
	err := s.db.QueryRow(ctx, `
		UPDATE saved_items SET remind_at = $4, reminded_at = NULL
		WHERE id = $1 AND org_id = $2 AND user_id = $3
		RETURNING kind, item_id, place, label, remind_at, created_at`, id, orgID, userID, at).
		Scan(&it.Kind, &it.ItemID, &it.Place, &it.Label, &it.RemindAt, &it.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("set reminder: %w", err)
	}
	s.changed(userID, protocol.TypeSavedChanged)
	return &it, nil
}

// Unsave takes something off the caller's list.
func (s *Service) Unsave(ctx context.Context, orgID, userID, id uuid.UUID) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM saved_items WHERE id = $1 AND org_id = $2 AND user_id = $3`, id, orgID, userID)
	if err != nil {
		return fmt.Errorf("unsave: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return errNotFound
	}
	s.changed(userID, protocol.TypeSavedChanged)
	return nil
}

// RemindDue raises an Activity item for every reminder due by now, once each,
// and says how many it raised. Anything the person can no longer open is
// marked done without a word.
func (s *Service) RemindDue(ctx context.Context, now time.Time) (int, error) {
	rows, err := s.db.Query(ctx, `
		UPDATE saved_items SET reminded_at = $1
		WHERE id IN (
			SELECT id FROM saved_items
			WHERE remind_at IS NOT NULL AND reminded_at IS NULL AND remind_at <= $1
			ORDER BY remind_at LIMIT 500 FOR UPDATE SKIP LOCKED)
		RETURNING id, org_id, user_id, kind, item_id, place, label, reminded_at`, now)
	if err != nil {
		return 0, fmt.Errorf("due reminders: %w", err)
	}
	type due struct {
		id, org, user     uuid.UUID
		kind, item, place string
		label             string
		claimed           time.Time
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.id, &d.org, &d.user, &d.kind, &d.item, &d.place, &d.label, &d.claimed); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan reminder: %w", err)
		}
		list = append(list, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("due reminders: %w", err)
	}

	sent := 0
	for _, d := range list {
		live, err := s.check(ctx, d.org, d.user, d.kind, d.item, d.place)
		if err != nil {
			s.logger.Warn().Err(err).Msg("could not check a saved item before reminding")
			continue
		}
		if live == nil {
			continue
		}
		label := d.label
		if live.Label != "" {
			label = clip(live.Label, 300)
		}
		data := map[string]any{"savedId": d.id.String(), "kind": d.kind, "itemId": d.item, "where": live.Where}
		for k, v := range live.Extra {
			data[k] = v
		}
		if s.notifier == nil {
			continue
		}
		if err := s.notifier.Notify(ctx, d.org, d.user, KindReminder, reminderTitle(d.kind), label, data); err != nil {
			s.logger.Warn().Err(err).Msg("could not raise a reminder")
			// Handed back to the next sweep, on whichever server takes it,
			// unless the person set a new time meanwhile.
			if _, err := s.db.Exec(ctx, `UPDATE saved_items SET reminded_at = NULL WHERE id = $1 AND reminded_at = $2`, d.id, d.claimed); err != nil {
				s.logger.Warn().Err(err).Msg("could not hand a reminder back")
			}
			continue
		}
		sent++
		// The list stops showing it as coming, on every device.
		s.changed(d.user, protocol.TypeSavedChanged)
	}
	return sent, nil
}

func reminderTitle(kind string) string {
	switch kind {
	case "message":
		return "Reminder: a message you saved"
	case "task":
		return "Reminder: a task you saved"
	case "file":
		return "Reminder: a file you saved"
	case "email":
		return "Reminder: an email you saved"
	}
	return "Reminder"
}

// Run sends due reminders every so often until ctx ends.
func (s *Service) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			if _, err := s.RemindDue(ctx, now); err != nil && ctx.Err() == nil {
				s.logger.Warn().Err(err).Msg("reminder sweep failed")
			}
		}
	}
}

func (s *Service) changed(userID uuid.UUID, kind string) {
	if s.broadcaster != nil {
		s.broadcaster.BroadcastToUser(userID.String(), protocol.NewMessage(kind, map[string]any{}))
	}
}
