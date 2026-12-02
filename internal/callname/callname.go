// Package callname decides what a call is called, for whoever is looking at it.
//
// A typed title always wins: a scheduled, standing or recurring meeting keeps
// the name somebody gave it. A call nobody named is named when it is shown, not
// when it is made, and for the person looking (decision 66):
//
//   - from a channel: "#design call";
//   - otherwise after the people in it, leaving out whoever is looking:
//     "Call with Bob", "Call with Alice, Pat and 2 others";
//   - and with nobody else in it yet, after whoever started it: "Olivia's call".
//
// Nothing here is written to the database. A call from a direct message used to
// be saved with the conversation's name as its caller saw it, which is the other
// person, so the person called then saw their own name over the call.
package callname

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// MaxTitle is the longest name somebody may give a call by renaming it.
const MaxTitle = 120

// Facts are what a call's name is made from, as one person sees it.
type Facts struct {
	// Title is what somebody typed, or "" for a call nobody named.
	Title string
	// Channel is the name of the channel the call was started in, or "" for a
	// call from a direct message or from no conversation at all.
	Channel string
	// Others are the first few people in the call other than whoever is looking,
	// in the order they are named, and OtherCount how many there are in all.
	Others     []string
	OtherCount int
	// Creator is the name of whoever started the call.
	Creator string
}

// Name is what the call is called.
func Name(f Facts) string {
	if t := strings.TrimSpace(f.Title); t != "" {
		return t
	}
	if ch := strings.TrimLeft(strings.TrimSpace(f.Channel), "#"); ch != "" {
		return "#" + ch + " call"
	}
	if f.OtherCount > 0 && len(f.Others) > 0 {
		return "Call with " + List(f.Others, f.OtherCount)
	}
	if c := strings.TrimSpace(f.Creator); c != "" {
		return c + "'s call"
	}
	return "Call"
}

// GuestName is what somebody from outside the organization is told a call is
// called: its typed name, or else whoever invited them, "Call with Olivia
// Owner". Not the channel's name nor the other people in it, which are the
// organization's business and which a guest page shows before any passcode.
func GuestName(f Facts) string {
	if t := strings.TrimSpace(f.Title); t != "" {
		return t
	}
	if c := strings.TrimSpace(f.Creator); c != "" {
		return "Call with " + c
	}
	return "Call"
}

// ForGuest is GuestName for one call, or "Call" if it cannot be read.
func ForGuest(ctx context.Context, db Querier, orgID, callID uuid.UUID) (string, error) {
	facts, err := Load(ctx, db, orgID, Nobody, []uuid.UUID{callID})
	if err != nil {
		return "Call", err
	}
	return GuestName(facts[callID]), nil
}

// List names people the way a sentence does: "Ravi", "Ravi and Sam",
// "Ravi, Sam and Tom", "Ravi, Sam and 2 others". names holds the first of them
// and total how many there are, so a call of fifty is not read in full to name
// two. The same wording as namesList on the web.
func List(names []string, total int) string {
	if total < len(names) {
		total = len(names)
	}
	switch {
	case len(names) == 0:
		return ""
	case total == 1:
		return names[0]
	case total == 2 && len(names) >= 2:
		return names[0] + " and " + names[1]
	case total == 3 && len(names) >= 3:
		return names[0] + ", " + names[1] + " and " + names[2]
	}
	shown := names[:min(2, len(names))]
	rest := total - len(shown)
	others := "others"
	if rest == 1 {
		others = "other"
	}
	return fmt.Sprintf("%s and %d %s", strings.Join(shown, ", "), rest, others)
}

// Querier is the part of a pool or a transaction this reads with.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Nobody is the viewer for a name nobody in particular reads: a guest, an
// email, the minutes. Nobody is left out of it.
var Nobody = uuid.Nil

// factsQuery reads, for each call, what its name is made from as $3 sees it.
//
// The people are the call's participants: the ones it was made for, and anybody
// added since who answered or came. Somebody rung into it who never picked up
// was not in it. A call between two from a direct message has exactly those two,
// so whoever is looking sees the other. Whoever started it is named first, then
// everybody else by name, which keeps the name the same from one look to the next.
//
// Only a call that needs them has its people read: a typed title or a channel
// already says everything.
const factsQuery = `
	SELECT c.id, COALESCE(BTRIM(c.title), ''),
	       CASE WHEN ch.type IS DISTINCT FROM 'dm' THEN COALESCE(BTRIM(ch.name), '') ELSE '' END,
	       COALESCE(cu.name, ''), o.names, o.total
	FROM calls c
	LEFT JOIN users cu ON cu.id = c.created_by
	LEFT JOIN channels ch ON ch.id = c.channel_id
	CROSS JOIN LATERAL (
		SELECT COALESCE((ARRAY_AGG(x.name ORDER BY x.id = c.created_by DESC, LOWER(x.name), x.id))[1:3], '{}') AS names,
		       COUNT(*) AS total
		FROM (
			SELECT u.id, u.name
			FROM call_participants p JOIN users u ON u.id = p.user_id
			WHERE p.call_id = c.id AND p.user_id <> $3
			  AND NOT (p.rung_at IS NOT NULL AND p.joined_at IS NULL AND p.answered_at IS NULL)
			  AND COALESCE(BTRIM(c.title), '') = ''
			  AND (ch.type = 'dm' OR COALESCE(BTRIM(ch.name), '') = '')
		) x
	) o
	WHERE c.org_id = $1 AND c.id = ANY($2)`

// Load reads what each call's name is made from, as viewer sees it.
func Load(ctx context.Context, db Querier, orgID, viewer uuid.UUID, callIDs []uuid.UUID) (map[uuid.UUID]Facts, error) {
	out := map[uuid.UUID]Facts{}
	if len(callIDs) == 0 {
		return out, nil
	}
	rows, err := db.Query(ctx, factsQuery, orgID, callIDs, viewer)
	if err != nil {
		return nil, fmt.Errorf("read what calls are called: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var f Facts
		var total int64
		if err := rows.Scan(&id, &f.Title, &f.Channel, &f.Creator, &f.Others, &total); err != nil {
			return nil, fmt.Errorf("scan what a call is called: %w", err)
		}
		f.OtherCount = int(total)
		out[id] = f
	}
	return out, rows.Err()
}

// Names is what viewer calls each of these calls. A call not found in the
// organization is left out.
func Names(ctx context.Context, db Querier, orgID, viewer uuid.UUID, callIDs []uuid.UUID) (map[uuid.UUID]string, error) {
	facts, err := Load(ctx, db, orgID, viewer, callIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]string, len(facts))
	for id, f := range facts {
		out[id] = Name(f)
	}
	return out, nil
}

// For is what viewer calls one call, or "Call" if it cannot be read.
func For(ctx context.Context, db Querier, orgID, viewer, callID uuid.UUID) (string, error) {
	names, err := Names(ctx, db, orgID, viewer, []uuid.UUID{callID})
	if err != nil {
		return "Call", err
	}
	if n, ok := names[callID]; ok {
		return n, nil
	}
	return "Call", nil
}

// CleanTitle is a name somebody typed, as it is kept: trimmed, with runs of
// white space (a pasted line break, a tab) made one space, and control
// characters dropped. "" means no name.
func CleanTitle(raw string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.TrimSpace(raw) {
		switch {
		case unicode.IsSpace(r):
			space = true
			continue
		case unicode.IsControl(r), r == utf8.RuneError:
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

// ValidTitle says why a new name for a call is refused, or "" when it is fine.
func ValidTitle(clean string) string {
	n := utf8.RuneCountInString(clean)
	switch {
	case n == 0:
		return "give the call a name"
	case n > MaxTitle:
		return fmt.Sprintf("a call's name is at most %d characters", MaxTitle)
	}
	return ""
}

// autoNamedQuery says whether a title is only what the conversation is called:
// a channel's name, or, from a direct message, one of its two people, which is
// what the chat page used to save as the title of every call it started.
const autoNamedQuery = `
	SELECT EXISTS (
		SELECT 1 FROM channels ch
		WHERE ch.id = $1 AND ch.org_id = $2
		  AND (
		    (ch.type <> 'dm' AND BTRIM(ch.name) = $3)
		    OR (ch.type = 'dm' AND EXISTS (
		          SELECT 1 FROM channel_members m JOIN users u ON u.id = m.user_id
		          WHERE m.channel_id = ch.id AND BTRIM(u.name) = $3))
		  ))`

// QueryRower is the part of a pool or a transaction a single answer is read with.
type QueryRower interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// TypedTitle is the title a new call from a conversation keeps: what somebody
// typed, and nothing when it is only the conversation's own name. A page opened
// before this change still sends that name, and kept, it would win over the
// name worked out for each person.
func TypedTitle(ctx context.Context, db QueryRower, orgID uuid.UUID, channelID *uuid.UUID, title *string) (*string, error) {
	if title == nil {
		return nil, nil
	}
	clean := CleanTitle(*title)
	if clean == "" {
		return nil, nil
	}
	if channelID != nil {
		var auto bool
		if err := db.QueryRow(ctx, autoNamedQuery, *channelID, orgID, clean).Scan(&auto); err != nil {
			return nil, fmt.Errorf("check a call's title: %w", err)
		}
		if auto {
			return nil, nil
		}
	}
	return &clean, nil
}
