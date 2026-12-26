package pgtypes_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/teamup/teamup/internal/pgtypes"
	"github.com/teamup/teamup/internal/testsupport"
)

// ids is the size of list the busy endpoints pass to `= ANY($1)`.
func ids(n int) []uuid.UUID {
	out := make([]uuid.UUID, n)
	for i := range out {
		out[i] = uuid.New()
	}
	return out
}

// Without a native codec pgx encodes a uuid.UUID through driver.Valuer: it
// formats every id as text and parses the text back into 16 bytes. On the
// task list that alone was 18% of the server's CPU: about 20 allocations an
// id. With the codec an id is copied as bytes; what is left is pgx boxing each
// array element, which every array type pays.
func TestRegisterEncodesUUIDListsWithoutTextRoundTrip(t *testing.T) {
	m := pgtype.NewMap()
	pgtypes.Register(m)

	list := ids(1000)
	buf := make([]byte, 0, 64*1024)
	if _, err := m.Encode(pgtype.UUIDArrayOID, pgtype.BinaryFormatCode, list, buf); err != nil {
		t.Fatalf("encode: %v", err)
	}
	allocs := testing.AllocsPerRun(20, func() {
		if _, err := m.Encode(pgtype.UUIDArrayOID, pgtype.BinaryFormatCode, list, buf[:0]); err != nil {
			t.Fatalf("encode: %v", err)
		}
	})
	if perID := allocs / float64(len(list)); perID > 3 {
		t.Fatalf("encoding an id allocated %.1f times; want at most 3, not a text round trip (about 20)", perID)
	}
}

// The codec must not change what is sent: the same 16 bytes per id.
func TestRegisterEncodesTheSameBytes(t *testing.T) {
	list := ids(50)

	plain := pgtype.NewMap()
	want, err := plain.Encode(pgtype.UUIDArrayOID, pgtype.BinaryFormatCode, list, nil)
	if err != nil {
		t.Fatalf("encode without codec: %v", err)
	}

	m := pgtype.NewMap()
	pgtypes.Register(m)
	got, err := m.Encode(pgtype.UUIDArrayOID, pgtype.BinaryFormatCode, list, nil)
	if err != nil {
		t.Fatalf("encode with codec: %v", err)
	}
	if string(got) != string(want) {
		t.Fatal("the codec changed the bytes sent for a list of ids")
	}
}

func BenchmarkEncodeUUIDList(b *testing.B) {
	list := ids(1000)
	buf := make([]byte, 0, 64*1024)
	for _, tc := range []struct {
		name     string
		register bool
	}{{"valuer", false}, {"native", true}} {
		b.Run(tc.name, func(b *testing.B) {
			m := pgtype.NewMap()
			if tc.register {
				pgtypes.Register(m)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := m.Encode(pgtype.UUIDArrayOID, pgtype.BinaryFormatCode, list, buf[:0]); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// With the codec in place, the ways TeamUp reads and writes ids still work
// against a real PostgreSQL: lists, single ids, NULLs, and ids read as text.
func TestIDsRoundTripThroughPostgres(t *testing.T) {
	pool := testsupport.DB(t)
	ctx := context.Background()

	list := ids(3)
	var back []uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT array_agg(u ORDER BY o) FROM unnest($1::uuid[]) WITH ORDINALITY AS t(u, o)`, list).Scan(&back); err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(back) != len(list) || back[0] != list[0] || back[2] != list[2] {
		t.Fatalf("list came back as %v, want %v", back, list)
	}

	var one uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT $1::uuid`, list[1]).Scan(&one); err != nil || one != list[1] {
		t.Fatalf("single id: got %v, %v", one, err)
	}

	var missing *uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT NULL::uuid`).Scan(&missing); err != nil || missing != nil {
		t.Fatalf("NULL id: got %v, %v", missing, err)
	}
	var none *uuid.UUID
	var isNull bool
	if err := pool.QueryRow(ctx, `SELECT $1::uuid IS NULL`, none).Scan(&isNull); err != nil || !isNull {
		t.Fatalf("nil *uuid.UUID: sent as NULL %v, %v", isNull, err)
	}

	var text string
	if err := pool.QueryRow(ctx, `SELECT $1::uuid`, list[0]).Scan(&text); err != nil || text != list[0].String() {
		t.Fatalf("id read as text: got %q, %v", text, err)
	}
	var asText uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT $1::text::uuid`, list[0].String()).Scan(&asText); err != nil || asText != list[0] {
		t.Fatalf("id sent as text: got %v, %v", asText, err)
	}
}
