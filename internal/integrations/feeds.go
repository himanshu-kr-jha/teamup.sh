package integrations

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/feeds"
)

// FeedSink is where code events go besides tasks: the feeds of a connected
// repository (internal/feeds). Publishing is best effort: a feed that cannot
// be reached is logged, and never makes GitHub or Bitbucket send the event
// again, which would move tasks and notify people twice.
type FeedSink interface {
	PublishCode(ctx context.Context, e feeds.CodeEvent) error
	ConnectionRemoved(ctx context.Context, connectionID uuid.UUID) error
}

// SetFeeds sends code events to feeds as well.
func (s *Service) SetFeeds(f FeedSink) { s.feeds = f }

// reviewEvents is a review's state as a feed event; other reviews (a comment,
// a request withdrawn) are not posted.
var reviewEvents = map[string]string{
	"approved":          "pull.approved",
	"changes_requested": "pull.changes_requested",
}

// checkSuiteEvents is a finished GitHub check suite's conclusion as an event.
var checkSuiteEvents = map[string]string{
	"success": "build.done", "neutral": "build.done", "skipped": "build.done",
	"failure": "build.failed", "timed_out": "build.failed", "action_required": "build.failed",
	"cancelled": "build.cancelled",
}

// commitStatusEvents is a Bitbucket commit status as an event.
var commitStatusEvents = map[string]string{
	"SUCCESSFUL": "build.done", "FAILED": "build.failed", "STOPPED": "build.cancelled", "INPROGRESS": "build.started",
}

type deliveryKey struct{}

// withDelivery keeps which delivery is being handled, so each card made from
// it has a delivery id of its own that a retry repeats. A delivery with no id
// is named by its body.
func withDelivery(ctx context.Context, provider, delivery string, body []byte) context.Context {
	if delivery == "" {
		sum := sha256.Sum256(body)
		delivery = "sha256:" + hex.EncodeToString(sum[:])
	}
	return context.WithValue(ctx, deliveryKey{}, provider+":"+delivery)
}

func deliveryOf(ctx context.Context) string {
	id, _ := ctx.Value(deliveryKey{}).(string)
	return id
}

// publish hands one card to the feeds of its repository.
func (s *Service) publish(ctx context.Context, c *connection, repoID uuid.UUID, what string, card feeds.Card) {
	if s.feeds == nil || repoID == uuid.Nil {
		return
	}
	delivery := deliveryOf(ctx)
	if delivery == "" {
		return
	}
	card.Source = c.Provider
	err := s.feeds.PublishCode(ctx, feeds.CodeEvent{OrgID: c.OrgID, ConnectionID: c.ID, RepositoryID: repoID,
		Source: c.Provider, DeliveryID: delivery + "#" + what, Card: card})
	if err != nil {
		s.logger.Warn().Err(err).Str("provider", c.Provider).Msg("code event not sent to its feeds")
	}
}

// pullCode is a stored pull request as a card's code block, with its
// reviewers and checks as TeamUp has them now.
func (s *Service) pullCode(ctx context.Context, provider string, pr *storedPull, p pullInfo) *feeds.Code {
	code := &feeds.Code{Provider: provider, Repository: pr.repoName, Number: pr.number, Author: pr.author,
		Head: p.Head, Base: p.Base, State: pr.state}
	if code.State == "merged" {
		code.MergeCommit = p.MergeCommit
	}
	_ = s.db.QueryRow(ctx, `SELECT checks FROM code_pull_requests WHERE id = $1`, pr.id).Scan(&code.Checks)
	rows, err := s.db.Query(ctx, `
		SELECT login, state FROM code_pull_request_reviewers WHERE pull_request_id = $1 ORDER BY login`, pr.id)
	if err == nil {
		for rows.Next() {
			var r feeds.Review
			if rows.Scan(&r.Name, &r.State) == nil {
				code.Reviews = append(code.Reviews, r)
			}
		}
		rows.Close()
	}
	return code
}

// publishPull posts what happened to a pull request. actor is who did it,
// when somebody other than the author did.
func (s *Service) publishPull(ctx context.Context, c *connection, pr *storedPull, p pullInfo, event, actor string) {
	if s.feeds == nil {
		return
	}
	code := s.pullCode(ctx, c.Provider, pr, p)
	code.Actor = actor
	commit := p.HeadSHA
	if code.MergeCommit != "" {
		commit = code.MergeCommit
	}
	s.publish(ctx, c, pr.repoID, fmt.Sprintf("pull-%d-%s", pr.number, event), feeds.Card{Event: event,
		Title: fmt.Sprintf("#%d %s", pr.number, pr.title), URL: pr.url, Branch: p.Head, Commit: commit, Code: code})
}

// ciResult is a finished (or started) build of a commit, and the open pull
// requests it is the checks of.
type ciResult struct {
	name, event, commit, branch, checks, url string
	pulls                                    []ciPull
}

type ciPull struct {
	id  uuid.UUID
	url string
}

// publishCI posts a build: once on each pull request it is for, on that pull
// request's thread, or once on the commit's when it is for none.
func (s *Service) publishCI(ctx context.Context, c *connection, repoID uuid.UUID, repoName string, ci ciResult) {
	if s.feeds == nil || ci.event == "" {
		return
	}
	card := func() feeds.Card {
		return feeds.Card{Event: ci.event, Branch: ci.branch, Commit: ci.commit, URL: ci.url,
			Pipeline: &feeds.Pipeline{Name: firstNonEmpty(ci.name, "Checks")}}
	}
	if len(ci.pulls) == 0 {
		cd := card()
		cd.Code = &feeds.Code{Provider: c.Provider, Repository: repoName, Checks: ci.checks}
		s.publish(ctx, c, repoID, "ci-"+ci.commit, cd)
		return
	}
	for _, p := range ci.pulls {
		pr := &storedPull{provider: c.Provider, id: p.id, repoID: repoID, repoName: repoName}
		var info pullInfo
		if err := s.db.QueryRow(ctx, `
			SELECT number, title, html_url, state, head_branch, base_branch, author_login FROM code_pull_requests WHERE id = $1
		`, p.id).Scan(&pr.number, &pr.title, &pr.url, &pr.state, &info.Head, &info.Base, &pr.author); err != nil {
			continue
		}
		cd := card()
		cd.Code = s.pullCode(ctx, c.Provider, pr, info)
		if p.url != "" {
			cd.URL = p.url
		}
		s.publish(ctx, c, repoID, fmt.Sprintf("ci-%s-pull-%d", ci.commit, pr.number), cd)
	}
}

// pushed is a push to a repository's main branch.
type pushed struct {
	branch, commit, url, by string
	commits                 []commitInfo
}

// publishPush posts a push to the main branch; pushes to other branches are
// work in progress, and stay in the tasks they name.
func (s *Service) publishPush(ctx context.Context, c *connection, repo repoInfo, p pushed) {
	if s.feeds == nil || len(p.commits) == 0 {
		return
	}
	var repoID uuid.UUID
	if err := s.db.QueryRow(ctx, `SELECT id FROM code_repositories WHERE connection_id = $1 AND external_id = $2`,
		c.ID, repo.ExternalID).Scan(&repoID); err != nil {
		return
	}
	messages := make([]string, len(p.commits))
	card := feeds.Card{Event: "push.done", Branch: p.branch, Commit: p.commit, URL: p.url}
	for i, cm := range p.commits {
		messages[i] = cm.Message
		if cm.SHA == p.commit {
			card.OccurredAt = cm.At
		}
	}
	if card.Commit == "" {
		card.Commit = p.commits[len(p.commits)-1].SHA
	}
	card.Text = feeds.CommitLines(messages)
	n := len(p.commits)
	card.Code = &feeds.Code{Provider: c.Provider, Repository: repo.FullName,
		Author: firstNonEmpty(p.by, p.commits[len(p.commits)-1].AuthorLogin), Commits: &n}
	s.publish(ctx, c, repoID, "push-"+strings.ToLower(card.Commit), card)
}
