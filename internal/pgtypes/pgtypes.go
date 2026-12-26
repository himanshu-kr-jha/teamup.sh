// Package pgtypes holds the PostgreSQL type registrations every connection
// TeamUp opens must share, so the server and the tests send values the same
// way.
package pgtypes

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	pgxuuid "github.com/vgarvardt/pgx-google-uuid/v5"
)

// Register adds TeamUp's codecs to a connection's type map.
//
// uuid.UUID implements driver.Valuer, and without a codec of its own pgx
// encodes it through that: every id is formatted as text and parsed back into
// 16 bytes, about 20 allocations an id. Lists passed to `= ANY($1)` made that
// the largest single cost of the server. The codec copies the bytes instead.
func Register(m *pgtype.Map) {
	pgxuuid.Register(m)
}

// AfterConnect registers the codecs on a new connection. It is meant for
// pgxpool.Config.AfterConnect, and calls next first when one is given.
func AfterConnect(next func(context.Context, *pgx.Conn) error) func(context.Context, *pgx.Conn) error {
	return func(ctx context.Context, conn *pgx.Conn) error {
		if next != nil {
			if err := next(ctx, conn); err != nil {
				return err
			}
		}
		Register(conn.TypeMap())
		return nil
	}
}
