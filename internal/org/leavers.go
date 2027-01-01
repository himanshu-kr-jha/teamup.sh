package org

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/quota"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// LeaverFiles is Drive's side of deactivating somebody: their Drive files are
// handed to a receiver in the same transaction. An interface, so this package
// does not depend on Drive; *drive.Service satisfies it.
type LeaverFiles interface {
	// LeaverFilesContents is the Drive files the person owns, wherever they
	// are, trash included, and their bytes. It makes nothing: somebody who
	// never used Drive answers 0, 0.
	LeaverFilesContents(ctx context.Context, orgID, userID uuid.UUID) (fileCount int, bytes int64, err error)
	// HandOverLeaverFiles hands the person's Drive to receiverID inside tx, the
	// transaction that deactivates them. The answered function (nil allowed)
	// runs once the transaction has committed, and never when it rolls back:
	// Drive tells the receiver there.
	HandOverLeaverFiles(ctx context.Context, tx pgx.Tx, orgID, actorID, leaverID, receiverID uuid.UUID) (func(context.Context), error)
}

// StorageUsage is what each person uses and may use, so the deactivate dialog
// can warn when the receiver would be full. *quota.Service satisfies it.
type StorageUsage interface {
	People(ctx context.Context, orgID uuid.UUID) (*quota.People, error)
}

// MemberMail is TeamUp Mail's side of a member joining and leaving, inside
// the transaction that adds or deactivates them; *mailbox.Service satisfies
// it. Each answered function (nil allowed) runs once that has committed.
type MemberMail interface {
	// ProvisionAsTx gives a new member a mailbox while mailboxes are on,
	// with the local part the administrator chose ("" for the pattern's),
	// refusing a personal email on TeamUp Mail (mail stage 9).
	ProvisionAsTx(ctx context.Context, tx pgx.Tx, orgID, userID uuid.UUID, localPart string) (func(context.Context), error)
	// LeaverTx revokes a leaver's app passwords and does with their mailbox
	// what mode says ("forward", "keep" or "close"; "" for forward to the
	// receiver when they have a mailbox, else keep), read-only for
	// receiverID (uuid.Nil for nobody); its addresses stay reserved.
	LeaverTx(ctx context.Context, tx pgx.Tx, orgID, actorID, userID uuid.UUID, mode string, receiverID uuid.UUID) (func(context.Context), error)
	// MailAddresses is the main address of everybody whose own mailbox is
	// active, by person.
	MailAddresses(ctx context.Context, orgID uuid.UUID) (map[uuid.UUID]string, error)
}

// MailChoice is what the deactivate dialog chose for the leaver's mail:
// Mode "forward", "keep" or "close" ("" for the default, forward to the
// receiver), and To the receiver (nil for the default receiver, found as for
// Drive's hand-over).
type MailChoice struct {
	Mode string
	To   *uuid.UUID
}

// errBadMailMode refuses a mode that is none of the three.
var errBadMailMode = apperrors.New(apperrors.CodeBadRequest, "Choose forward, keep or close for their mail.")

// errBadMailTo refuses a receiver who is not an active member of the
// caller's organization, or is the person leaving.
var errBadMailTo = apperrors.New(apperrors.CodeBadRequest,
	"Choose an active member of your organization, other than the person leaving, to receive their mail.")

// ParseMailChoice reads ?mail= and ?mailTo= as given in a request.
func ParseMailChoice(mode, to string) (MailChoice, error) {
	switch mode {
	case "", "forward", "keep", "close":
	default:
		return MailChoice{}, errBadMailMode
	}
	out := MailChoice{Mode: mode}
	if to != "" {
		id, err := uuid.Parse(to)
		if err != nil {
			return MailChoice{}, errBadMailTo
		}
		out.To = &id
	}
	return out, nil
}

// SetMemberMail wires the mailboxes. Without it adding and deactivating
// somebody touch no mail.
func (s *Service) SetMemberMail(m MemberMail) { s.memberMail = m }

// SetLeaverFiles wires Drive. Without it deactivating somebody hands nothing
// over and works as it did before Drive.
func (s *Service) SetLeaverFiles(f LeaverFiles) { s.leaverFiles = f }

// SetStorageUsage wires what people use. Without it every receiver is shown
// as using nothing, with no limit.
func (s *Service) SetStorageUsage(u StorageUsage) { s.usage = u }

// Receiver is somebody who may receive a leaver's Drive files, with what they
// use and may use (quotaBytes null for no limit).
type Receiver struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	UsedBytes  int64     `json:"usedBytes"`
	QuotaBytes *int64    `json:"quotaBytes"`
	// HasMailbox says their mail can be forwarded to them.
	HasMailbox bool `json:"hasMailbox"`
}

// LeaverMail is what the deactivate dialog's "Their mail" needs: whether the
// person has a mailbox at all, and its address.
type LeaverMail struct {
	HasMailbox bool   `json:"hasMailbox"`
	Address    string `json:"address,omitempty"`
}

// UserHandover is what deactivating somebody would do with their Drive files:
// who receives them unless somebody else is chosen, what they hold, and who
// may receive them.
type UserHandover struct {
	DefaultReceiverID uuid.UUID  `json:"defaultReceiverId"`
	FileCount         int        `json:"fileCount"`
	Bytes             int64      `json:"bytes"`
	Receivers         []Receiver `json:"receivers"`
	// Mail is the person's mailbox, for the dialog's "Their mail".
	Mail LeaverMail `json:"mail"`
}

// errBadFilesTo refuses a receiver who is not an active member of the
// caller's organization, is the person leaving, or is not a person at all.
var errBadFilesTo = apperrors.New(apperrors.CodeBadRequest,
	"Choose an active member of your organization, other than the person leaving, to receive their Drive files.")

// ParseFilesTo reads a filesTo as given in a request: empty is no choice
// (nil); anything that is not an id is refused as no active member is.
func ParseFilesTo(raw string) (*uuid.UUID, error) {
	if raw == "" {
		return nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, errBadFilesTo
	}
	return &id, nil
}

// leaverReceiver is who receives somebody's Drive files when nobody is
// chosen: their nearest manager on the org chart, found as leave approvers
// are (from every team they are on, up through the parents, the managers at
// the smallest distance), the first by name when several are as near. Never
// the person themself, never somebody deactivated. With none, actorID.
func leaverReceiver(ctx context.Context, q querier, orgID, userID, actorID uuid.UUID) (uuid.UUID, error) {
	var manager uuid.UUID
	err := q.QueryRow(ctx, `
		WITH RECURSIVE up AS (
			SELECT t.id, t.parent_id, t.manager_id, 1 AS depth
			FROM teams t JOIN team_members tm ON tm.team_id = t.id
			WHERE tm.user_id = $2 AND t.org_id = $1 AND t.deleted_at IS NULL
			UNION
			SELECT p.id, p.parent_id, p.manager_id, up.depth + 1
			FROM teams p JOIN up ON p.id = up.parent_id
			WHERE p.org_id = $1 AND p.deleted_at IS NULL AND up.depth < 20
		)
		SELECT m.id FROM up
		JOIN users m ON m.id = up.manager_id AND m.org_id = $1
		            AND m.deleted_at IS NULL AND COALESCE(m.is_active, true)
		WHERE up.manager_id <> $2
		ORDER BY up.depth, lower(COALESCE(m.name, '')), m.name, m.id
		LIMIT 1`, orgID, userID).Scan(&manager)
	if errors.Is(err, pgx.ErrNoRows) {
		return actorID, nil
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("find the receiver: %w", err)
	}
	return manager, nil
}

// requireActiveInOrg answers ErrNotFound for somebody who does not exist, is
// deactivated, or is in another organization.
func requireActiveInOrg(ctx context.Context, q querier, orgID, userID uuid.UUID) error {
	var ok bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM users
		               WHERE id = $1 AND org_id = $2 AND deleted_at IS NULL AND COALESCE(is_active, true))`,
		userID, orgID).Scan(&ok); err != nil {
		return fmt.Errorf("read member: %w", err)
	}
	if !ok {
		return apperrors.ErrNotFound
	}
	return nil
}

// UserHandover answers what deactivating userID would hand over from Drive,
// to whom by default, and who could receive it. It makes and moves nothing.
func (s *Service) UserHandover(ctx context.Context, orgID, userID, actorID uuid.UUID) (*UserHandover, error) {
	if err := requireActiveInOrg(ctx, s.db, orgID, userID); err != nil {
		return nil, err
	}
	receiver, err := leaverReceiver(ctx, s.db, orgID, userID, actorID)
	if err != nil {
		return nil, err
	}
	out := &UserHandover{DefaultReceiverID: receiver, Receivers: []Receiver{}}
	if s.leaverFiles != nil {
		out.FileCount, out.Bytes, err = s.leaverFiles.LeaverFilesContents(ctx, orgID, userID)
		if err != nil {
			return nil, err
		}
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, COALESCE(name, '') FROM users
		WHERE org_id = $1 AND id <> $2 AND deleted_at IS NULL AND COALESCE(is_active, true)
		ORDER BY lower(COALESCE(name, '')), name, id`, orgID, userID)
	if err != nil {
		return nil, fmt.Errorf("list receivers: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var r Receiver
		if err := rows.Scan(&r.ID, &r.Name); err != nil {
			return nil, fmt.Errorf("list receivers: %w", err)
		}
		out.Receivers = append(out.Receivers, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list receivers: %w", err)
	}
	if s.memberMail != nil {
		addresses, err := s.memberMail.MailAddresses(ctx, orgID)
		if err != nil {
			return nil, err
		}
		if a, ok := addresses[userID]; ok {
			out.Mail = LeaverMail{HasMailbox: true, Address: a}
		}
		for i := range out.Receivers {
			_, out.Receivers[i].HasMailbox = addresses[out.Receivers[i].ID]
		}
	}
	if s.usage != nil {
		people, err := s.usage.People(ctx, orgID)
		if err != nil {
			return nil, err
		}
		byID := make(map[uuid.UUID]quota.Person, len(people.People))
		for _, p := range people.People {
			byID[p.UserID] = p
		}
		for i := range out.Receivers {
			if p, ok := byID[out.Receivers[i].ID]; ok {
				out.Receivers[i].UsedBytes = p.UsedBytes
				out.Receivers[i].QuotaBytes = p.QuotaBytes
			}
		}
	}
	return out, nil
}

// DeactivateUserHandingOver deactivates somebody as DeactivateUser does and,
// with Drive wired, hands their Drive files to filesTo, or with none to the
// default receiver (their nearest manager, otherwise actorID), inside the same
// transaction: if the hand-over fails, they are not deactivated. filesTo must
// be an active member of the organization other than the person leaving,
// checked before anything changes. What Drive does once the deactivation has
// committed (telling the receiver) runs after the commit.
func (s *Service) DeactivateUserHandingOver(ctx context.Context, orgID, userID, actorID uuid.UUID, filesTo *uuid.UUID) error {
	return s.DeactivateUserWithChoices(ctx, orgID, userID, actorID, filesTo, MailChoice{})
}

// DeactivateUserWithChoices is DeactivateUserHandingOver with what happens to
// the person's mail chosen too (stage 8): mail.To, when given, must be an
// active member other than the person leaving, checked before anything
// changes; without it the receiver is the Drive files' default one.
func (s *Service) DeactivateUserWithChoices(ctx context.Context, orgID, userID, actorID uuid.UUID, filesTo *uuid.UUID, mail MailChoice) error {
	switch mail.Mode {
	case "", "forward", "keep", "close":
	default:
		return errBadMailMode
	}
	if mail.To != nil {
		if *mail.To == userID {
			return errBadMailTo
		}
		if err := requireActiveInOrg(ctx, s.db, orgID, *mail.To); err != nil {
			if errors.Is(err, apperrors.ErrNotFound) {
				return errBadMailTo
			}
			return err
		}
	}
	if filesTo != nil {
		if *filesTo == userID {
			return errBadFilesTo
		}
		if err := requireActiveInOrg(ctx, s.db, orgID, *filesTo); err != nil {
			if errors.Is(err, apperrors.ErrNotFound) {
				return errBadFilesTo
			}
			return err
		}
	}
	if s.leaverFiles == nil {
		return s.deactivateUser(ctx, orgID, userID, actorID, mail, nil)
	}
	var after func(context.Context)
	err := s.deactivateUser(ctx, orgID, userID, actorID, mail, func(tx pgx.Tx) error {
		var receiver uuid.UUID
		if filesTo != nil {
			// The receiver stays active until the hand-over commits.
			var id uuid.UUID
			err := tx.QueryRow(ctx, `
				SELECT id FROM users
				WHERE id = $1 AND org_id = $2 AND deleted_at IS NULL AND COALESCE(is_active, true)
				FOR SHARE`, *filesTo, orgID).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				return errBadFilesTo
			}
			if err != nil {
				return fmt.Errorf("check receiver: %w", err)
			}
			receiver = *filesTo
		} else {
			r, err := leaverReceiver(ctx, tx, orgID, userID, actorID)
			if err != nil {
				return err
			}
			receiver = r
		}
		fn, err := s.leaverFiles.HandOverLeaverFiles(ctx, tx, orgID, actorID, userID, receiver)
		if err != nil {
			return fmt.Errorf("hand over their Drive files: %w", err)
		}
		after = fn
		return nil
	})
	if err != nil {
		return err
	}
	if after != nil {
		after(context.WithoutCancel(ctx))
	}
	return nil
}

// mailReceiver is who reads a leaver's mail: mail.To, held active until the
// deactivation commits, or the Drive files' default receiver; nobody for
// "close", or when nobody deactivates them through the members screen
// (actorID uuid.Nil).
func mailReceiver(ctx context.Context, tx pgx.Tx, orgID, userID, actorID uuid.UUID, mail MailChoice) (uuid.UUID, error) {
	if mail.Mode == "close" || actorID == uuid.Nil {
		return uuid.Nil, nil
	}
	if mail.To == nil {
		return leaverReceiver(ctx, tx, orgID, userID, actorID)
	}
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		SELECT id FROM users
		WHERE id = $1 AND org_id = $2 AND deleted_at IS NULL AND COALESCE(is_active, true)
		FOR SHARE`, *mail.To, orgID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, errBadMailTo
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("check the mail's receiver: %w", err)
	}
	return id, nil
}
