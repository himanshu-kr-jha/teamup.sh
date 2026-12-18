package drive

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// MaxSearchResults is the most a search answers.
const MaxSearchResults = 50

// maxSearchWords is the most words of a search that are looked for; a search
// longer than that is not a name anybody types.
const maxSearchWords = 20

// SearchItem is an item a search found, with the folders it sits in: from its
// space's root down to the folder holding it, both included.
type SearchItem struct {
	Item
	Path []Crumb `json:"path"`
}

// seenBy is the SQL rule for "the caller may see item i", with the caller's id
// as the parameter named by user ("$1"). It says in SQL what roleOf says in
// Go, so a search or a zip can ask the database for everything somebody may
// see at once; the two change together. Stage 3 knows the owner, the person
// whose My files it is, and the organization folder; sharing (stage 4) and
// team folders (stage 5) add their grants here.
func seenBy(i, user string) string {
	return fmt.Sprintf(`(%[1]s.owner_id = %[2]s
		OR (%[1]s.space_kind = 'personal' AND %[1]s.space_user_id = %[2]s)
		OR %[1]s.space_kind = 'org')`, i, user)
}

// likeEscape makes s match only itself in a LIKE pattern: %, _ and the escape
// character \ lose their meaning.
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// searchWords splits a search into its words, ignoring the spaces around and
// between them.
func searchWords(q string) []string {
	words := strings.Fields(q)
	if len(words) > maxSearchWords {
		words = words[:maxSearchWords]
	}
	return words
}

// Search finds the files and folders whose names hold every word of q,
// ignoring case, among everything the caller may see in every space and not
// in the trash; best match first, at most MaxSearchResults, each with its
// path. A space's root is never a result.
//
// Best match first: the name, or the name without its last extension, is the
// search itself; then a name that starts with it; then a name with a word
// (after a space, "-", "_" or ".") starting with its first word; then anything
// else holding the words. Within each, shorter names first, then by name.
func (s *Service) Search(ctx context.Context, orgID, userID uuid.UUID, q string) ([]SearchItem, error) {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	words := searchWords(q)
	if len(words) == 0 {
		return []SearchItem{}, nil
	}
	query := strings.Join(words, " ")
	first := likeEscape(words[0])

	args := []any{orgID, userID, query, likeEscape(query) + "%",
		"% " + first + "%", "%-" + first + "%", `%\_` + first + "%", "%." + first + "%"}
	var match []string
	for _, w := range words {
		args = append(args, "%"+likeEscape(w)+"%")
		match = append(match, fmt.Sprintf(`lower(i.name) LIKE lower($%d) ESCAPE '\'`, len(args)))
	}
	args = append(args, MaxSearchResults)

	sql := `SELECT` + rowColumns + rowFrom + `
		WHERE i.org_id = $1 AND i.parent_id IS NOT NULL AND i.trashed_at IS NULL
		AND ` + seenBy("i", "$2") + `
		AND ` + strings.Join(match, " AND ") + `
		ORDER BY
			CASE
				WHEN lower(i.name) = lower($3) OR lower(regexp_replace(i.name, '\.[^.]*$', '')) = lower($3) THEN 1
				WHEN lower(i.name) LIKE lower($4) ESCAPE '\' THEN 2
				WHEN lower(i.name) LIKE lower($5) ESCAPE '\' OR lower(i.name) LIKE lower($6) ESCAPE '\'
				  OR lower(i.name) LIKE lower($7) ESCAPE '\' OR lower(i.name) LIKE lower($8) ESCAPE '\' THEN 3
				ELSE 4
			END,
			char_length(i.name), lower(i.name), i.name, i.id
		LIMIT $` + fmt.Sprint(len(args))
	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("drive: search: %w", err)
	}
	var found []*row
	for rows.Next() {
		r, err := scanRow(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("drive: search: %w", err)
		}
		found = append(found, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("drive: search: %w", err)
	}

	paths, err := pathsOf(ctx, s.db, orgID, userID, found)
	if err != nil {
		return nil, err
	}
	out := make([]SearchItem, 0, len(found))
	for _, r := range found {
		// The SQL rule and roleOf say the same; this keeps them honest.
		if roleOf(r, userID) == "" {
			continue
		}
		out = append(out, SearchItem{Item: r.item(userID), Path: paths[r.ID]})
	}
	return out, nil
}

// pathsOf is pathOf for many items at once, in one query: each item's crumbs
// from its space's root to its parent, cut where one is not the caller's to
// see.
func pathsOf(ctx context.Context, q querier, orgID, userID uuid.UUID, items []*row) (map[uuid.UUID][]Crumb, error) {
	out := make(map[uuid.UUID][]Crumb, len(items))
	starts := make([]uuid.UUID, 0, len(items))
	for _, it := range items {
		out[it.ID] = []Crumb{}
		if it.ParentID != nil {
			starts = append(starts, it.ID)
		}
	}
	if len(starts) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `
		WITH RECURSIVE up AS (
			SELECT d.id AS start, d.parent_id AS id, 1 AS n FROM drive_items d WHERE d.id = ANY($1) AND d.org_id = $2
			UNION ALL
			SELECT up.start, d.parent_id, up.n + 1 FROM drive_items d JOIN up ON d.id = up.id
			WHERE d.parent_id IS NOT NULL AND up.n < 1000
		)
		SELECT up.start,`+rowColumns+rowFrom+` JOIN up ON up.id = i.id ORDER BY up.start, up.n DESC`, starts, orgID)
	if err != nil {
		return nil, fmt.Errorf("drive: paths: %w", err)
	}
	defer rows.Close()
	ups := map[uuid.UUID][]*row{}
	for rows.Next() {
		var start uuid.UUID
		var it row
		if err := rows.Scan(&start, &it.ID, &it.OrgID, &it.SpaceKind, &it.SpaceUserID, &it.SpaceTeamID, &it.ParentID, &it.Kind, &it.Name,
			&it.OwnerID, &it.ObjectKey, &it.ContentType, &it.SizeBytes, &it.LinkAccess, &it.UpdatedAt,
			&it.TrashedAt, &it.TrashedBy, &it.TrashRootID, &it.TrashedFromID,
			&it.OwnerName, &it.UpdatedByName, &it.TrashedByName); err != nil {
			return nil, fmt.Errorf("drive: paths: %w", err)
		}
		ups[start] = append(ups[start], &it)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("drive: paths: %w", err)
	}
	for start, up := range ups {
		out[start] = crumbsFor(up, userID)
	}
	return out, nil
}
