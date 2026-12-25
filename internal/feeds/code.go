package feeds

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// GitHub and Bitbucket feeds read the organization's connection to them,
// which internal/integrations keeps: it receives the provider's events,
// checks their signatures, moves tasks, and then hands each event's card to
// PublishCode. From there on it is any feed's event: queued once per
// delivery, chosen or skipped, and delivered by the worker.

// CodeEvent is one event from a code host, as internal/integrations sends it.
type CodeEvent struct {
	OrgID, ConnectionID, RepositoryID uuid.UUID
	// Source is github or bitbucket.
	Source string
	// DeliveryID is the provider's delivery and which card of it, such as
	// "github:<delivery>#pull-12", so a retried delivery is queued once.
	DeliveryID string
	Card       Card
}

// CodeRepository is a repository a code feed reads.
type CodeRepository struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Private bool      `json:"private"`
	// Present is false once the repository left the connection: the feed
	// then receives nothing.
	Present bool `json:"present"`
}

// CodeSource is what the form offers for a GitHub or Bitbucket feed.
type CodeSource struct {
	Connected    bool             `json:"connected"`
	Account      string           `json:"account"`
	Repositories []CodeRepository `json:"repositories"`
	// Every says whether the asker may make a feed of every repository: an
	// organization admin, or a channel's admin for that channel. A member's
	// own feed reads one repository they can see.
	Every bool `json:"every"`
}

// isConnectedSource says whether a source sends through a connection rather
// than a hook of its own.
func isConnectedSource(source string) bool {
	return source == SourceGitHub || source == SourceBitbucket
}

// activeConnection is the organization's working connection to a provider.
func (s *Service) activeConnection(ctx context.Context, orgID uuid.UUID, provider string) (uuid.UUID, string, error) {
	var id uuid.UUID
	var account string
	err := s.db.QueryRow(ctx, `
		SELECT id, account FROM code_connections WHERE org_id = $1 AND provider = $2 AND status = 'active'
	`, orgID, provider).Scan(&id, &account)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, "", nil
	}
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("find connection: %w", err)
	}
	return id, account, nil
}

func providerName(source string) string {
	if source == SourceBitbucket {
		return "Bitbucket"
	}
	return "GitHub"
}

// seenByCondition is the SQL condition for a repository r the person $N may
// follow in their own feed: a public one, or one of a project they hold
// access to (internal/integrations records it, approved or found there).
func seenByCondition(n int) string {
	return fmt.Sprintf(`(NOT r.private OR EXISTS (
		SELECT 1 FROM project_access_grants g
		WHERE g.project_id = r.project_id AND g.user_id = $%d AND g.revoked_at IS NULL))`, n)
}

// errNotYourRepository refuses a member's own feed of a repository they cannot see.
var errNotYourRepository = apperrors.New(apperrors.CodeForbidden,
	"Your own feed can follow one repository you have access to: a public one, or one of a project you were given access to.")

// codeSource checks what a new GitHub or Bitbucket feed is to read: the
// organization's active connection and, unless it reads every repository,
// one of that connection's present repositories. With seenBy, the feed is a
// member's own: it reads one repository, and one that person can see.
func (s *Service) codeSource(ctx context.Context, orgID uuid.UUID, source, repository string, seenBy *uuid.UUID) (*uuid.UUID, *uuid.UUID, error) {
	conn, _, err := s.activeConnection(ctx, orgID, source)
	if err != nil {
		return nil, nil, err
	}
	if conn == uuid.Nil {
		return nil, nil, apperrors.Field(apperrors.CodeValidation, "source",
			"Connect "+providerName(source)+" first, in Organization, Integrations.")
	}
	repository = strings.TrimSpace(repository)
	if repository == "" {
		if seenBy != nil {
			return nil, nil, errNotYourRepository
		}
		return &conn, nil, nil
	}
	refused := apperrors.Field(apperrors.CodeValidation, "repositoryId",
		"Choose a repository "+providerName(source)+" is connected to, or every repository.")
	id, err := uuid.Parse(repository)
	if err != nil {
		return nil, nil, refused
	}
	var present, seen bool
	who := uuid.Nil
	if seenBy != nil {
		who = *seenBy
	}
	if err := s.db.QueryRow(ctx, `
		SELECT TRUE, `+seenByCondition(3)+` FROM code_repositories r WHERE r.id = $1 AND r.connection_id = $2 AND r.present
	`, id, conn, who).Scan(&present, &seen); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, fmt.Errorf("check repository: %w", err)
	}
	switch {
	case !present:
		return nil, nil, refused
	case seenBy != nil && !seen:
		return nil, nil, errNotYourRepository
	}
	return &conn, &id, nil
}

// Repositories is what a GitHub or Bitbucket feed can read, for the form:
// every repository for a channel's admins (with that channel) and for
// organization admins; for anybody else, without a channel, the ones their
// own feed may follow.
func (s *Service) Repositories(ctx context.Context, a Actor, source string, channelID *uuid.UUID) (CodeSource, error) {
	if !isConnectedSource(source) {
		return CodeSource{}, apperrors.Field(apperrors.CodeValidation, "source", "Only GitHub and Bitbucket have repositories here.")
	}
	every := true
	if channelID != nil {
		if !a.OrgAdmin && !s.chat.IsChannelAdmin(ctx, *channelID, a.UserID) {
			return CodeSource{}, apperrors.New(apperrors.CodeNotFound, "channel not found")
		}
	} else if !a.OrgAdmin {
		every = false
	}
	out := CodeSource{Repositories: []CodeRepository{}, Every: every}
	conn, account, err := s.activeConnection(ctx, a.OrgID, source)
	if err != nil || conn == uuid.Nil {
		return out, err
	}
	out.Connected, out.Account = true, account
	rows, err := s.db.Query(ctx, `
		SELECT r.id, r.full_name, r.private, r.present FROM code_repositories r
		WHERE r.connection_id = $1 AND r.present AND ($2 OR `+seenByCondition(3)+`)
		ORDER BY LOWER(r.full_name), r.id`, conn, every, a.UserID)
	if err != nil {
		return out, fmt.Errorf("list repositories: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var r CodeRepository
		if err := rows.Scan(&r.ID, &r.Name, &r.Private, &r.Present); err != nil {
			return out, fmt.Errorf("scan repository: %w", err)
		}
		out.Repositories = append(out.Repositories, r)
	}
	return out, rows.Err()
}

// PublishCode queues a code host's event for every feed reading its
// repository: that connection's feeds of the repository and of every
// repository. Each feed's copy is named after the repository's TeamUp
// project, else the feed's project, else the repository itself.
func (s *Service) PublishCode(ctx context.Context, e CodeEvent) error {
	var teamProject string
	if err := s.db.QueryRow(ctx, `
		SELECT COALESCE(p.name, '') FROM code_repositories r
		LEFT JOIN projects p ON p.id = r.project_id AND p.deleted_at IS NULL
		WHERE r.id = $1 AND r.connection_id = $2
	`, e.RepositoryID, e.ConnectionID).Scan(&teamProject); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("find repository: %w", err)
	}
	rows, err := s.db.Query(ctx, `SELECT `+feedColumns+feedFrom+`
		WHERE f.org_id = $1 AND f.source = $2 AND f.connection_id = $3
		  AND (f.repository_id IS NULL OR f.repository_id = $4)
		ORDER BY f.created_at, f.id`, e.OrgID, e.Source, e.ConnectionID, e.RepositoryID)
	if err != nil {
		return fmt.Errorf("find code feeds: %w", err)
	}
	var feeds []*Feed
	for rows.Next() {
		f, err := s.scanFeed(rows)
		if err != nil {
			rows.Close()
			return fmt.Errorf("scan feed: %w", err)
		}
		feeds = append(feeds, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("find code feeds: %w", err)
	}

	var errs []error
	for _, f := range feeds {
		card := e.Card
		if card.Code != nil {
			code := *card.Code
			card.Code = &code
		}
		repoName := ""
		if card.Code != nil {
			repoName = card.Code.Repository[strings.LastIndex(card.Code.Repository, "/")+1:]
		}
		card.Project = first(teamProject, f.Project, card.Project, repoName)
		Normalise(&card)
		if _, err := s.Enqueue(ctx, f, card, e.DeliveryID, false); err != nil {
			errs = append(errs, fmt.Errorf("feed %s: %w", f.ID, err))
		}
	}
	return errors.Join(errs...)
}

// ConnectionRemoved archives every person's conversation with a feed of the
// connection, before the connection and with it its feeds are deleted: the
// conversations could not be found afterwards.
func (s *Service) ConnectionRemoved(ctx context.Context, connectionID uuid.UUID) error {
	rows, err := s.db.Query(ctx, `SELECT id FROM feeds WHERE connection_id = $1`, connectionID)
	if err != nil {
		return fmt.Errorf("find the connection's feeds: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return fmt.Errorf("find the connection's feeds: %w", err)
	}
	for _, id := range ids {
		if err := s.chat.ArchiveFeedInboxes(ctx, id); err != nil {
			return err
		}
	}
	return nil
}
