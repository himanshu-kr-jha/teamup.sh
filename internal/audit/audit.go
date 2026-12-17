// Package audit writes who changed what, from what to what, to audit_logs.
//
// The table has existed since migration 0001; this is the one place that
// writes it. A caller passes its transaction, so a row commits or rolls back
// with the change it records.
package audit

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// Execer is a pool, a connection or a transaction.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Entry is one row of audit_logs.
type Entry struct {
	OrgID uuid.UUID
	// ActorID is who made the change; uuid.Nil writes NULL.
	ActorID      uuid.UUID
	Action       string
	ResourceType string
	ResourceID   *uuid.UUID
	// Old and New are marshalled to JSON; nil writes NULL.
	Old, New any
}

// Write records e. Its time is the moment it is written, not the start of
// the transaction, so two rows written in one change keep their order.
func Write(ctx context.Context, db Execer, e Entry) error {
	var actor *uuid.UUID
	if e.ActorID != uuid.Nil {
		a := e.ActorID
		actor = &a
	}
	oldJSON, err := marshal(e.Old)
	if err != nil {
		return fmt.Errorf("audit: old value: %w", err)
	}
	newJSON, err := marshal(e.New)
	if err != nil {
		return fmt.Errorf("audit: new value: %w", err)
	}
	var kind *string
	if e.ResourceType != "" {
		kind = &e.ResourceType
	}
	if _, err := db.Exec(ctx, `
		INSERT INTO audit_logs (org_id, user_id, action, resource_type, resource_id, old_value, new_value, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, clock_timestamp())`,
		e.OrgID, actor, e.Action, kind, e.ResourceID, oldJSON, newJSON); err != nil {
		return fmt.Errorf("audit: write %s: %w", e.Action, err)
	}
	return nil
}

// marshal is v as JSON, or nil (SQL NULL) for nil.
func marshal(v any) ([]byte, error) {
	if v == nil {
		return nil, nil
	}
	return json.Marshal(v)
}
