package mailbox

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

// Sender pictures (.scratch/mail/spec.md, "Sender pictures and BIMI"): who an
// address on a message is, as TeamUp's own tables know it. A person of the
// organization is shown with their TeamUp picture; the organization itself
// (noreply@ any of its proved domains, a shared inbox, a team address, an
// alias to several people) with its logo; anybody else with initials.
//
// Only the caller's own organization is looked at, so nobody learns a
// picture, or that an address belongs to somebody, across organizations on
// one server. Nothing is fetched from anywhere: a picture is only ever this
// server's own address for a person's stored picture.

// Sender is what the screens show beside an address.
type Sender struct {
	// Picture is the person's TeamUp picture, this server's own address for
	// it; empty for none.
	Picture string
	// Organization says the address is the organization's own.
	Organization bool
}

// ownPicture is a picture address of this server, as Settings stores it:
// /api/users/<id>/avatar?v=<version>, for that very person.
var ownPicture = regexp.MustCompile(`^/api/users/([0-9a-f-]{36})/avatar\?v=[0-9a-f]{1,64}$`)

// pictureOf is a person's stored picture address when it is this server's
// own, for them; anything else (an address somebody typed, another site's)
// is never passed on.
func pictureOf(userID uuid.UUID, stored string) string {
	m := ownPicture.FindStringSubmatch(stored)
	if m == nil || !strings.EqualFold(m[1], userID.String()) {
		return ""
	}
	return stored
}

// Senders says, of each address that TeamUp knows in orgID, who it is.
// Addresses it does not know are left out of the answer.
func (s *Service) Senders(ctx context.Context, orgID uuid.UUID, addresses []string) (map[string]Sender, error) {
	out := map[string]Sender{}
	want := make([]string, 0, len(addresses))
	seen := map[string]bool{}
	for _, a := range addresses {
		a = strings.ToLower(strings.TrimSpace(a))
		if a != "" && !seen[a] {
			seen[a] = true
			want = append(want, a)
		}
	}
	if len(want) == 0 {
		return out, nil
	}
	// noreply@ every proved domain of the organization is the organization,
	// whether or not TeamUp's own messages come from it yet.
	domains, err := s.db.Query(ctx, `
		SELECT name FROM mail_domains WHERE org_id = $1 AND verified_at IS NOT NULL AND removed_at IS NULL`, orgID)
	if err != nil {
		return nil, fmt.Errorf("read the organization's mail domains: %w", err)
	}
	proved := map[string]bool{}
	for domains.Next() {
		var name string
		if err := domains.Scan(&name); err != nil {
			domains.Close()
			return nil, err
		}
		proved[strings.ToLower(name)] = true
	}
	domains.Close()
	if err := domains.Err(); err != nil {
		return nil, err
	}
	for _, a := range want {
		local, domain, ok := strings.Cut(a, "@")
		if ok && local == "noreply" && proved[domain] {
			out[a] = Sender{Organization: true}
		}
	}

	// An address is the organization's or a person's while it is not
	// released: a person's old and removed addresses stay theirs.
	rows, err := s.db.Query(ctx, `
		SELECT a.address, a.kind, COALESCE(mb.kind, ''), mb.user_id, COALESCE(u.avatar_url, '')
		FROM mail_addresses a
		LEFT JOIN mailboxes mb ON mb.id = a.mailbox_id AND mb.org_id = a.org_id
		LEFT JOIN users u ON u.id = mb.user_id AND u.org_id = a.org_id
		WHERE a.org_id = $1 AND a.address = ANY($2) AND a.released_at IS NULL`, orgID, want)
	if err != nil {
		return nil, fmt.Errorf("read who the senders are: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var address, kind, boxKind, avatar string
		var user *uuid.UUID
		if err := rows.Scan(&address, &kind, &boxKind, &user, &avatar); err != nil {
			return nil, err
		}
		switch {
		case kind == "team" || kind == "noreply" || (kind == "alias" && boxKind == ""):
			// A team address, an alias to several people, noreply@.
			out[address] = Sender{Organization: true}
		case boxKind == KindShared || boxKind == "noreply":
			out[address] = Sender{Organization: true}
		case boxKind == KindPersonal && user != nil:
			if _, org := out[address]; !org {
				out[address] = Sender{Picture: pictureOf(*user, avatar)}
			}
		}
	}
	return out, rows.Err()
}
