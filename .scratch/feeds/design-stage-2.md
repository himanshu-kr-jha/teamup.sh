# Feeds stage 2: technical design

Status: built on branch `feeds-s2`, on top of `feeds-s1` (25 December 2026).
Ticket: [issues/02-tool-cards.md](issues/02-tool-cards.md).
Stage 1's contract: [design.md](design.md); everything it says still holds unless this file changes it.

Stage 2 adds four things:

1. Cards of their own for Tekton (failing task and step of a pipeline, a dashboard link) and Harbor (replication, Harbor's default payload format).
2. GitLab as a new source, read through the same hook.
3. GitHub and Bitbucket feeds: the events `internal/integrations` already receives are delivered to feeds as well as to linked tasks.
4. A change key every later stage can thread on.

Private repositories: details are always shown in the feed's destination; whoever creates the feed decides (owner, 24 December 2026).
Nothing is hidden or shortened because a repository is private.

## 1. Migration `0075_feed_sources`

```sql
-- A GitHub or Bitbucket feed reads one connection: one repository of it, or
-- every repository when repository_id is NULL. Disconnecting the provider
-- removes its feeds; a repository is never deleted while its connection
-- lives (it is marked not present), so a feed of one outlives its removal
-- from the installation and simply receives nothing.
ALTER TABLE feeds ADD COLUMN IF NOT EXISTS connection_id UUID REFERENCES code_connections(id) ON DELETE CASCADE;
ALTER TABLE feeds ADD COLUMN IF NOT EXISTS repository_id UUID REFERENCES code_repositories(id) ON DELETE CASCADE;
-- Tekton Dashboard's address, for a link on events that carry none.
ALTER TABLE feeds ADD COLUMN IF NOT EXISTS dashboard_url VARCHAR(500) NOT NULL DEFAULT '';

ALTER TABLE feeds ADD CONSTRAINT feeds_code_connection_check
    CHECK ((source IN ('github', 'bitbucket')) = (connection_id IS NOT NULL));
ALTER TABLE feeds ADD CONSTRAINT feeds_code_repository_check
    CHECK (repository_id IS NULL OR connection_id IS NOT NULL);
-- A feed with an address of its own (the universal hook, GitLab) has a token.
ALTER TABLE feeds ADD CONSTRAINT feeds_hook_token_check
    CHECK (source NOT IN ('webhook', 'gitlab') OR token_hash IS NOT NULL);
-- GitLab sends its secret token in X-Gitlab-Token: always checked.
ALTER TABLE feeds ADD CONSTRAINT feeds_gitlab_verify_check
    CHECK (source <> 'gitlab' OR (verify = 'header' AND verify_header = 'X-Gitlab-Token'));
CREATE INDEX IF NOT EXISTS idx_feeds_connection ON feeds(connection_id) WHERE connection_id IS NOT NULL;
```

The down migration deletes GitHub and Bitbucket feeds, then drops the index, the constraints and the three columns.

## 2. Sources

| `source` | Address | Verification | Read by |
| --- | --- | --- | --- |
| `webhook` | `/api/hooks/<token>` | none, header or HMAC, as stage 1 | `Read`, every format |
| `gitlab` | `/api/hooks/<token>` | always the header `X-Gitlab-Token`, value made by TeamUp (`tuh_...`) and pasted in GitLab as the webhook's secret token | `Read`, which sees `X-Gitlab-Event` |
| `github` | none: events come through the GitHub connection's own webhook | the connection's signature, checked by `internal/integrations` as today | `internal/integrations` builds the card |
| `bitbucket` | none, likewise | likewise | likewise |

`Receive` accepts a token of a `webhook` or `gitlab` feed (stage 1 accepted `webhook` only).
A GitLab payload is read on a `webhook` feed too: the format is told by its header, not by the feed.
The header check is stage 1's `CheckHeader`: sha256 of the value, compared with `subtle.ConstantTimeCompare`.

`ReplaceToken` on a GitHub or Bitbucket feed is a 400 "this feed has no address of its own".
`urlHint` is `""` for them.

## 3. Card additions (`internal/feeds/card.go`, additive)

New kinds: `pull` (pull and merge requests) and `push` (a push to the default branch).
`kindOf`: `pull.*` is `pull`, `push.*` is `push`.

New blocks, every field optional and cleaned and cut by `Normalise`:

```go
// Code is the pull request, or the push, an event is about.
type Code struct {
    Provider    string   `json:"provider,omitempty"`    // github, bitbucket, gitlab
    Repository  string   `json:"repository,omitempty"`  // owner/name (up to 300)
    Number      int      `json:"number,omitempty"`      // the pull request; 0 for a push
    Author      string   `json:"author,omitempty"`      // who opened it, or who pushed
    Actor       string   `json:"actor,omitempty"`       // who did this: approved, merged, was asked to review
    Head        string   `json:"head,omitempty"`        // source branch
    Base        string   `json:"base,omitempty"`        // target branch
    State       string   `json:"state,omitempty"`       // open, draft, merged, closed
    Checks      string   `json:"checks,omitempty"`      // passing, failing, pending
    Reviews     []Review `json:"reviews,omitempty"`     // at most 20
    MergeCommit string   `json:"mergeCommit,omitempty"` // the merge's commit, once merged
    Commits     *int     `json:"commits,omitempty"`     // how many a push brought
}

type Review struct {
    Name  string `json:"name"`
    State string `json:"state"` // requested, approved, changes_requested, commented
}

// Replication is a Harbor replication's result.
type Replication struct {
    Trigger     string `json:"trigger,omitempty"`     // MANUAL, SCHEDULE, EVENT_BASED
    Source      string `json:"source,omitempty"`      // where from
    Destination string `json:"destination,omitempty"` // where to
    Succeeded   *int   `json:"succeeded,omitempty"`   // artifacts copied
    Failed      *int   `json:"failed,omitempty"`      // artifacts that were not
}
```

`Card` gains `Code *Code json:"code,omitempty"` and `Replication *Replication json:"replication,omitempty"`.

### 3.1 The catalogue

`CatalogueGroup` gains `Sources []string json:"sources"`: which sources the form offers the group for.
Builds: all four sources. Tasks, Images, Deploys, Other: `webhook`.
A new group, Code, for all four sources:

| Event | Default status | Title | Chosen by default |
| --- | --- | --- | --- |
| `pull.opened` | running | Pull request opened | yes |
| `pull.ready` | running | Ready for review | yes |
| `pull.reopened` | running | Pull request reopened | yes |
| `pull.review_requested` | pending | Review asked for | yes |
| `pull.approved` | success | Approved | yes |
| `pull.changes_requested` | warning | Changes asked for | yes |
| `pull.reviewed` | info | Reviewed | no |
| `pull.updated` | info | New commits | no |
| `pull.merged` | success | Merged | yes |
| `pull.closed` | cancelled | Closed without merging | yes |
| `push.done` | info | Pushed to the default branch | yes |

A CI result is a build: `build.started`, `build.done`, `build.failed`, `build.cancelled`, with a `code` block when it is about a pull request.
So "Build failed" in a GitHub feed is a failed check suite, and it alerts like any failure.

`DefaultEventsFor(source)` is the default events of the groups offered for the source; `Create` uses it when no events are given.
Choosing is unchanged.

### 3.2 Title of a pull card

`defaultTitle` for `pull.*`: `#<number> <title of the pull request>` is set by the reader, so the catalogue title is only the fallback.
For `push.done`: "Pushed <n> commits to <branch>".

### 3.3 The change key (for stage 3)

`Normalise` sets `changeKey`, first rule that applies:

1. A `code` block with a number and a repository: `pull:<provider>/<repository, lower case>#<number>`, for example `pull:github/acme/billing-api#12`.
   Every event of one pull request, its CI results included, has this key.
2. A commit: `commit:<sha>` (stage 1).
3. A project and a version: `version:<project>@<version>` (stage 1).
4. Otherwise `""`.

A pull card also carries `commit`, its head commit (or the merge commit once merged, in `code.mergeCommit` too), so stage 3 can join a Tekton build or a deploy of that commit, keyed `commit:<sha>`, to the pull request's thread.
GitHub and GitLab always send full 40-character commits; Bitbucket's commit status and push events do too.

## 4. Readers (`internal/feeds`)

### 4.1 `gitlab.go`

`Read` first: a request with an `X-Gitlab-Event` header is GitLab's.
Delivery id: `gitlab:` + the first of `Idempotency-Key`, `X-Gitlab-Event-UUID`, `X-Gitlab-Webhook-UUID`, else `gitlab:sha256:` + hex sha256 of the body (GitLab's retry sends the same body).
`card.source` is `gitlab`; `code.provider` is `gitlab`; `code.repository` is `project.path_with_namespace`.
`project`: the feed's project, else `project.name`.

| `X-Gitlab-Event` | What |
| --- | --- |
| `Merge Request Hook` | `object_attributes.action`: `open` `pull.opened`, `reopen` `pull.reopened`, `close` `pull.closed`, `merge` `pull.merged`, `approved` or `approval` `pull.approved`, `unapproved` or `unapproval` `pull.reviewed` with text "Approval withdrawn", `update`: new reviewers in `changes.reviewers` `pull.review_requested`, `changes.draft` from true to false `pull.ready`, `oldrev` present `pull.updated`, anything else `pull.updated` |
| `Pipeline Hook` | `object_attributes.status`: `created` `waiting_for_resource` `preparing` `pending` `scheduled` `manual` are `build.queued`, `running` `build.started`, `success` `build.done`, `failed` `build.failed`, `canceled` `skipped` `build.cancelled` |
| `Push Hook` | `push.done` when the ref is `refs/heads/<project.default_branch>`; otherwise `gitlab.push` (an event nothing chooses by default) |
| anything else | `gitlab.<object_kind>`, a plain card |

Merge request fields: `code.number` `iid`, `title` `!<iid> <title>`, `url` `object_attributes.url`, `code.head`/`base` the source and target branches, `code.state` from `state` (`opened` is `open`, or `draft` when `draft` or `work_in_progress`), `code.author` the user on `open`, `code.actor` the user otherwise, `code.reviews` from `reviewers` (state `requested`, or `approved` for an approval by them), `commit` `last_commit.id`, `code.mergeCommit` `merge_commit_sha`.
Pipeline fields: `pipeline.name` `object_attributes.name`, else "Pipeline"; `pipeline.run` `#<iid>` (or `#<id>`); the first `builds[]` with status `failed` gives `pipeline.task` its `stage` and `pipeline.step` its `name`; `durationSeconds` `duration`; `commit` `sha`; `branch` `ref` (unless `tag`, then `version` is the ref); `url` `object_attributes.url`, else `<project.web_url>/-/pipelines/<id>`; with `merge_request`, a `code` block with its `iid` (so the CI result joins the merge request's thread) and the title `!<iid> <title>: pipeline failed` reads from the catalogue's verb.

### 4.2 Tekton (`tekton.go`)

- `pipeline.task` and `pipeline.step` for a PipelineRun: from the older embedded `status.taskRuns` (`{"<name>": {"pipelineTaskName", "status": {"conditions", "steps"}}}`), the first whose `Succeeded` condition is `False`, and its first step with a non-zero exit code.
  Newer Tekton reports only `childReferences`; the TaskRun's own event names the step then.
- The dashboard link: when the event carries no URL and the feed has `dashboard_url`, `url` is `<dashboard_url>/#/namespaces/<metadata.namespace>/<pipelineruns|taskruns|customruns>/<metadata.name>`.

### 4.3 Harbor (`harbor.go`)

- Replication: `replication` block from `data.replication`: `trigger_type`, `src_resource.registry_name` and `namespace` (or `endpoint`), `dest_resource.registry_name` and `namespace`, the lengths of `successful_artifact` and `failed_artifact`; `text` is the job status and "<n> copied, <m> failed"; the image is the first artifact's `name_tag` when there is no repository.
- Harbor's default payload format (Notify type HTTP, payload format Default): a JSON object with `type` (such as `PUSH_ARTIFACT`) and `event_data`.
  It is read as the CloudEvent of the matching type (`PUSH_ARTIFACT` `harbor.artifact.pushed`, `PULL_ARTIFACT`, `DELETE_ARTIFACT`, `SCANNING_COMPLETED` `harbor.scan.completed`, `SCANNING_FAILED`, `SCANNING_STOPPED`, `REPLICATION` `harbor.replication.status.changed`, `QUOTA_EXCEED` `harbor.quota.exceeded`, `QUOTA_WARNING`, `TAG_RETENTION` `harbor.tag_retention.finished`), with `occur_at` (Unix seconds) as its time and `operator` as its operator.
  Delivery id: `harbor:sha256:` + hex sha256 of the body.

## 5. GitHub and Bitbucket into feeds

### 5.1 `internal/feeds/code.go`

```go
// CodeEvent is one event from a code host, as internal/integrations sends it.
type CodeEvent struct {
    OrgID, ConnectionID, RepositoryID uuid.UUID
    Source     string // github or bitbucket
    DeliveryID string // the provider's delivery, and which card of it: "github:<delivery>#pull-12"
    Card       Card
}

// PublishCode queues the event for every feed reading its repository: the
// feeds of that connection for that repository or for every repository.
// The card's project is the repository's TeamUp project, else the feed's,
// else the repository's own name. Enqueue does the rest, unchanged.
func (s *Service) PublishCode(ctx context.Context, e CodeEvent) error

// ConnectionRemoved archives the conversations of the connection's feeds
// before the connection, and with it the feeds, is deleted.
func (s *Service) ConnectionRemoved(ctx context.Context, connectionID uuid.UUID) error

// Repositories lists what a code feed can read, for the form (section 6).
func (s *Service) Repositories(ctx context.Context, a Actor, source string, channelID *uuid.UUID) (CodeSource, error)
```

```go
type CodeSource struct {
    Connected    bool             `json:"connected"`    // an active connection exists
    Account      string           `json:"account"`      // its GitHub organization or Bitbucket workspace
    Repositories []CodeRepository `json:"repositories"` // present ones, by name
    Every        bool             `json:"every"`        // a feed of every repository may be made (stage 4)
}
type CodeRepository struct {
    ID      uuid.UUID `json:"id"`
    Name    string    `json:"name"` // owner/name
    Private bool      `json:"private"`
    Present bool      `json:"present"`
}
```

`Feed` gains `Repository *CodeRepository json:"repository"` (null for every repository, and for webhook and GitLab feeds) and `DashboardURL string json:"dashboardUrl"`.

`CreateInput` gains `Source string json:"source"` (default `webhook`), `RepositoryID string json:"repositoryId"` (code feeds; empty for every repository) and `DashboardURL *string json:"dashboardUrl"` (webhook feeds; an `http` or `https` URL of up to 500 characters, or empty).
`UpdateInput` gains `DashboardURL *string json:"dashboardUrl"`.
A code feed needs the organization's active connection of that provider; a repository must be one of that connection's present repositories; anything else is a 400 on `source` or `repositoryId`.
Code feeds ignore `verify` (signatures are the connection's); a GitLab feed refuses any `verify` other than its own.
The source and the repository cannot be changed, like the destination.

### 5.2 `internal/integrations/feeds.go`

```go
// FeedSink is where code events go besides tasks: *feeds.Service.
type FeedSink interface {
    PublishCode(ctx context.Context, e feeds.CodeEvent) error
    ConnectionRemoved(ctx context.Context, connectionID uuid.UUID) error
}
func (s *Service) SetFeeds(f FeedSink)
```

`dispatch` and `bitbucketDispatch` take the delivery id.
After an event has been acted on for tasks, its cards are published; publishing is best effort and logged, never failing the provider's delivery, so a retry does not notify reviewers twice.
Each card's delivery id is `<provider>:<delivery>#<what>`, for example `github:<X-GitHub-Delivery>#pull-12`, so a retried delivery is queued once; with no delivery id, `<provider>:sha256:<hex of the body>#<what>`.
`Disconnect` calls `ConnectionRemoved` before deleting the connection.

| Provider event | Card |
| --- | --- |
| GitHub `pull_request` `opened` | `pull.opened` (state `draft` when it is one) |
| `ready_for_review` | `pull.ready` |
| `reopened` | `pull.reopened` |
| `review_requested` | `pull.review_requested`, actor the reviewer |
| `synchronize` | `pull.updated` |
| `closed` | `pull.merged` (actor the sender, merge commit `merge_commit_sha`) or `pull.closed` |
| `pull_request_review` `submitted` | `approved` `pull.approved`, `changes_requested` `pull.changes_requested`, `commented` `pull.reviewed`; actor the reviewer |
| `check_suite` `completed` | `build.done` (success, neutral, skipped), `build.failed` (failure, timed_out, action_required, startup_failure), `build.cancelled` (cancelled, stale); `pipeline.name` the app's name, `commit` `head_sha`, `branch` `head_branch`; one card per pull request it names (with its `code` block), or one without |
| `push` to `refs/heads/<repository.default_branch>` | `push.done`: `commit` the `after` commit, `code.commits`, `code.author` the pusher, `text` the first lines of the first five commits, `url` `compare` |
| Bitbucket `pullrequest:created` | `pull.opened` |
| `pullrequest:updated` | `pull.review_requested` when reviewers were added, else `pull.updated` |
| `pullrequest:approved` | `pull.approved` |
| `pullrequest:changes_request_created` | `pull.changes_requested` |
| `pullrequest:fulfilled` | `pull.merged` (merge commit `merge_commit.hash`) |
| `pullrequest:rejected` | `pull.closed` |
| `repo:commit_status_*` | `INPROGRESS` `build.started`, `SUCCESSFUL` `build.done`, `FAILED` `build.failed`, `STOPPED` `build.cancelled`; `pipeline.name` the status's `name`, `url` its `url`, `commit` `commit.hash`, `branch` `refname`; one card per open pull request from that branch, or one without |
| `repo:push` to the main branch | `push.done` per changed branch that is `repository.mainbranch.name`, or `main` or `master` when the payload does not say |

Every pull card's `code` has the reviews and checks TeamUp has stored for that pull request after this event, so each card shows the whole picture at that moment.
`url` is the pull request's page; `source` is the provider.

## 6. Routes

| Method and path | Who | Response |
| --- | --- | --- |
| `GET /api/feed-repositories?source=github&channelId=<id>` | that channel's admins and organization admins, every repository; without `channelId`, organization admins every repository, anybody else those their own feed may follow (stage 4) | 200 `CodeSource` with `every` |

Limits: unchanged; `feed-change` already covers `POST /api/feeds`.

## 7. Web (`web/src/features/feeds`, additive)

- `types.ts`: `FeedSource`, the `code` and `replication` blocks, kinds `pull` and `push`, `Feed.repository`, `Feed.dashboardUrl`, `CatalogueGroup.sources`, `CodeSource`.
- `api.ts`: `repositories(source, channelId?)`.
- `eventChoice.ts`: `groupsFor(groups, source)`.
- `cardView.ts`: pull rows (Repository, Branches `head` to `base`, Author, Reviews, Checks), push rows (Repository, Branch, Commit, Commits), build rows gain Repository and Pull request when there is a `code` block and say "Failed at" for the failing task; image rows gain Fixable and replication's From, To and Artifacts.
  The status badge of a pull card says what happened: Open, Draft, Ready, Review asked, Approved, Changes asked, Reviewed, Updated, Merged, Closed; its colour is the event's status, so merged is green and closed grey.
- `FeedForm.tsx`: when making a feed, "Receives from": Webhook (Tekton, Harbor, scripts), GitLab, GitHub, Bitbucket.
  GitHub and Bitbucket show a repository picker with "Every repository" first, or "Connect GitHub first in Organization, Integrations." when there is no connection; verification is hidden for them and for GitLab; the Tekton Dashboard address is a field for webhook feeds.
  Event groups are those offered for the source.
- `FeedManager.tsx`: a code feed's row says "GitHub, acme/billing-api" (or "every repository") instead of the address, and has no Replace URL.
- `FeedSecretDialog.tsx` and `snippets.ts`: a GitLab feed's dialog shows the address and the secret token with GitLab's steps (Settings, Webhooks, Add new webhook, URL, Secret token, Merge request events, Pipeline events, Push events).
- `admin/IntegrationsTab.tsx`: the disconnect confirmation says feeds from GitHub are removed too.

## 8. Tests

- `internal/feeds/read_test.go` and `testdata/`: `gitlab-merge-request-opened.json`, `gitlab-merge-request-approved.json`, `gitlab-pipeline-failed.json`, `gitlab-push.json`, `tekton-pipelinerun-failed-taskruns.json`, `harbor-replication-detail.json`, `harbor-default-push.json`; each asserts the exact card and delivery id.
- `card_test.go`: kinds, the new catalogue group and its sources, `DefaultEventsFor`, change keys (pull, commit, version), cleaning of `code` and `replication`.
- `code_test.go` (DB), with the hook: a GitLab feed refuses a missing or wrong `X-Gitlab-Token` (401) and queues a merge request with the right one; a GitHub feed's token does not exist.
- `code_test.go` (DB): creating code feeds (no connection, a repository of another connection, every repository), `PublishCode` reaching the repository's feeds and every-repository feeds and not another repository's, project rules, a repeated delivery queued once, `ConnectionRemoved` archiving conversations, the repositories route's permission.
- `internal/integrations/feeds_test.go` (DB, the real feeds service and chat): a GitHub pull request opened, reviewed and merged, a failed check suite and a push to the default branch each post their card in a channel feed of that repository; Bitbucket's pull request, commit status and push likewise; a push to another branch posts nothing; disconnecting removes the feeds and archives their conversations.
- `cmd/teamup/feeds_route_test.go`: `/api/feed-repositories` needs a session.
- Playwright, `meetings.y-feeds.spec.ts`: a GitLab feed refuses a missing or wrong token and posts merge request, pipeline and push cards; a Tekton feed's dashboard link and Harbor's replication; screenshots of the cards and the new feed form.
- Playwright, `meetings.y-github.spec.ts`: a channel feed of one repository posts the pull request, its checks, its review, its merge and the push to main, and not a push to another branch; disconnecting removes the feed; screenshots of the cards.
- Vitest: `cardView.test.ts` (pull, push, richer build and image rows), `eventChoice.test.ts` (`groupsFor`), `snippets.test.ts` (GitLab steps), `FeedsTab.test.tsx` (a GitHub feed's row, the source picker).

## Owner's answers (25 December 2026)

Each of these stands as built.

1. A GitHub or Bitbucket feed may read every repository of the connection, not only one; a channel's admin may choose any repository, private ones included, since whoever creates the feed decides.
   A member's own feed is the exception: see stage 4, section 5.
2. A failed CI result on a pull request (a GitHub check suite or a Bitbucket build status) is a failure and notifies phones, like a failed Tekton build.
3. Disconnecting GitHub or Bitbucket deletes its feeds (their messages stay); connecting again needs new feeds.
4. A Bitbucket push whose payload does not name the main branch counts as one to the default branch when the branch is `main` or `master`.
5. GitLab's secret token is always required for a GitLab feed.
6. Review comments, mentions and pushes to other branches are not posted to feeds.
