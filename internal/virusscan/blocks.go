package virusscan

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// Where a blocked item came from: virus_blocks.source (migration 0100).
const (
	SourceMailIn     = "mail_in"
	SourceMailOut    = "mail_out"
	SourceMailImport = "mail_import"
	SourceCompose    = "compose"
	SourceChat       = "chat"
	SourceTasks      = "tasks"
	SourceMeeting    = "meeting"
	SourceDrive      = "drive"
	SourcePicture    = "picture"
)

// Execer is what RecordBlock writes with: a pool, a connection or a
// transaction.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// RecordBlock counts one blocked item of the organization: where it came
// from and the signature only, never its name, subject or person (spec,
// section 11, "Data model"). signature is empty when it is not known.
func RecordBlock(ctx context.Context, db Execer, orgID uuid.UUID, source, signature string) error {
	var sig *string
	if signature != "" {
		sig = &signature
	}
	_, err := db.Exec(ctx, `INSERT INTO virus_blocks (org_id, source, signature) VALUES ($1, $2, $3)`, orgID, source, sig)
	return err
}
