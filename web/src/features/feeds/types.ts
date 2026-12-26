/**
 * The shapes of the Feeds API and of a card, exactly as the server's contract
 * writes them (.scratch/feeds/design.md, sections 3.2 and 5.1).
 */

export type FeedVerifyMode = 'none' | 'header' | 'hmac';

export type DestinationType = 'channel' | 'person' | 'team';

/** A channel, person or team, by id and name. */
export interface FeedTarget {
  type: DestinationType;
  id: string;
  name: string;
}

/** One place a feed posts, as the asker may see it (.scratch/feeds/design-destinations.md, section 5). */
export interface FeedDestination {
  id: string;
  type: DestinationType;
  /** The channel, person or team; '' (the nil id) when hidden. */
  targetId: string;
  /** '' when hidden. */
  name: string;
  /** A private channel the asker is not in: they are told only that there is one. */
  hidden: boolean;
  /** Applied after the feed's own; empty adds nothing. */
  filters: FeedFilters;
  /** Why nothing is posted there now, as "the channel was archived"; '' while it posts. */
  gone: string;
  /** A person who can no longer see the code feed's repository: their events are skipped. */
  noAccess: boolean;
  /** Whether the asker may remove it and change its filters. */
  canRemove: boolean;
  createdBy: { id: string; name: string } | null;
  createdAt: string;
}

/** One place a feed may be sent to, from GET /api/feed-destinations. */
export interface DestinationChoice {
  id: string;
  name: string;
  email?: string;
}

/** What the asker may add: every place for an organization admin, else channels they run and themselves. */
export interface DestinationChoices {
  channels: DestinationChoice[];
  people: DestinationChoice[];
  teams: DestinationChoice[];
}

/** Where a feed is to post, when it is made or one is added. */
export interface DestinationRequest {
  type: DestinationType;
  id: string;
  filters?: FeedFilters;
}

/** Where a feed's events come from: its own address, or a connected repository. */
export type FeedSource = 'webhook' | 'gitlab' | 'github' | 'bitbucket';

/** A repository a GitHub or Bitbucket feed reads. */
export interface CodeRepository {
  id: string;
  name: string; // owner/name
  private: boolean;
  /** False once the repository left the connection: the feed then receives nothing. */
  present: boolean;
}

/** What the form offers for a GitHub or Bitbucket feed. */
export interface CodeSource {
  connected: boolean;
  account: string;
  repositories: CodeRepository[];
  /** Whether a feed of every repository may be made: false for a member's own feed, which follows one they can see. */
  every: boolean;
}

/** What a feed passes beyond its events. Every filter set must pass; inside a list any entry may match. */
export interface FeedFilters {
  /** Failures and alerts (rollbacks) only. */
  failuresOnly: boolean;
  environments: string[];
  /** Globs: * is any run of characters, ? one character. */
  branches: string[];
  projects: string[];
}

export interface Feed {
  id: string;
  name: string;
  source: FeedSource;
  /** The first of its destinations, for readers of one. */
  destination: FeedTarget;
  /** Everywhere it posts, oldest first. */
  destinations: FeedDestination[];
  /** Whether the asker may change, test and delete it; otherwise they see only the destinations they may remove. */
  canManage: boolean;
  /** Shown on events that name no project. '' when unset. */
  project: string;
  /** ['*'] for everything, or catalogue names and possibly 'other'. */
  events: string[];
  filters: FeedFilters;
  /** Made by a person for themselves: only they (and organization admins) see it. */
  personal: boolean;
  verify: { mode: FeedVerifyMode; header: string }; // header is '' unless mode is 'header'
  /** The URL with the token hidden: "https://teamup.example.com/api/hooks/tuf_…Qx7a". */
  urlHint: string;
  createdBy: { id: string; name: string } | null;
  createdAt: string;
  updatedAt: string;
  lastEventAt: string | null;
  /** Events that gave up in the last 7 days. */
  failedCount: number;
  /** A GitHub or Bitbucket feed's repository; null for every repository, and for other sources. */
  repository: CodeRepository | null;
  /** Tekton Dashboard's address, for links on events that carry none. '' when unset. */
  dashboardUrl: string;
  /** A member's own GitHub or Bitbucket feed whose repository they can no longer see: its events are skipped until they can again. */
  noAccess: boolean;
}

export interface CreateFeedRequest {
  name: string; // 1 to 80 characters after trimming
  /** One destination; or send destinations, never both. */
  destination?: { type: DestinationType; id: string };
  /** Up to 20, each once, each with filters of its own if wanted. */
  destinations?: DestinationRequest[];
  project?: string; // up to 120 characters
  events?: string[]; // default: the catalogue's defaults
  filters?: FeedFilters;
  verify?: { mode: FeedVerifyMode; header?: string }; // header defaults to "Authorization"
  source?: FeedSource; // default webhook
  repositoryId?: string; // a GitHub or Bitbucket feed's repository; absent for every one
  dashboardUrl?: string; // a webhook feed's Tekton Dashboard
}

export interface UpdateFeedRequest {
  name?: string;
  project?: string;
  events?: string[];
  /** Sent whole; all lists empty and false clears them. */
  filters?: FeedFilters;
  /** Changing the mode, or the header's name, makes a new secret, returned once. */
  verify?: { mode: FeedVerifyMode; header?: string };
  dashboardUrl?: string;
}

export type FeedEventState = 'pending' | 'delivered' | 'skipped' | 'failed';

export interface FeedEvent {
  id: string;
  receivedAt: string;
  deliveredAt: string | null;
  state: FeedEventState;
  attempts: number;
  lastError: string;
  test: boolean;
  card: FeedCardData;
  /** What became of it at each destination; the fields above sum them up. */
  deliveries?: FeedDelivery[];
}

export interface FeedDelivery {
  destinationId: string;
  type: DestinationType;
  name: string;
  state: FeedEventState;
  attempts: number;
  lastError: string;
  deliveredAt: string | null;
}

export interface CatalogueEvent {
  name: string;
  title: string;
  default: boolean;
}

export interface CatalogueGroup {
  name: string; // "Builds", "Tasks", "Images", "Deploys", "Code", "Other"
  events: CatalogueEvent[];
  /** The sources the group is offered for; absent means every one. */
  sources?: FeedSource[];
}

export type FeedCardKind = 'build' | 'image' | 'deploy' | 'pull' | 'push' | 'plain';

export type ReviewState = 'requested' | 'approved' | 'changes_requested' | 'commented' | string;

/** The pull request, or the push, an event is about. */
export interface CodeBlock {
  provider?: string; // github, bitbucket, gitlab
  repository?: string; // owner/name
  number?: number; // the pull request; absent for a push
  author?: string; // who opened it, or who pushed
  actor?: string; // who did this: approved, merged, was asked to review
  head?: string;
  base?: string;
  state?: 'open' | 'draft' | 'merged' | 'closed' | string;
  checks?: 'passing' | 'failing' | 'pending' | string;
  reviews?: Array<{ name: string; state: ReviewState }>;
  mergeCommit?: string;
  commits?: number; // how many a push brought
}

/** A Harbor replication's result. */
export interface ReplicationBlock {
  trigger?: string;
  source?: string;
  destination?: string;
  succeeded?: number;
  failed?: number;
}
export type FeedStatus = 'pending' | 'running' | 'success' | 'failure' | 'cancelled' | 'warning' | 'info';

export interface FeedCardData {
  v: 1;
  kind: FeedCardKind;
  source: 'tekton' | 'harbor' | 'cloudevents' | 'simple' | 'test' | string;
  event: string; // "deploy.done"; up to 100
  status: FeedStatus;
  alert: boolean; // notified phones
  title: string; // up to 200; never empty
  text?: string; // up to 2000
  url?: string; // http(s) only; up to 2000
  project?: string; // up to 120
  version?: string; // up to 120
  previous?: string; // up to 120
  environment?: string; // up to 120
  server?: string; // up to 120
  commit?: string; // up to 64
  branch?: string; // up to 200
  durationSeconds?: number; // whole seconds, >= 0
  pipeline?: { name?: string; run?: string; task?: string; step?: string };
  image?: { repository?: string; tag?: string; digest?: string; url?: string };
  scan?: {
    status?: string; // Harbor's scan_status, as sent
    severity?: string; // "None", "Low", "Medium", "High", "Critical", "Unknown"
    total?: number;
    fixable?: number;
    counts?: Record<string, number>; // severity -> count
    scanner?: string;
  };
  code?: CodeBlock;
  replication?: ReplicationBlock;
  occurredAt: string; // RFC 3339
  /**
   * "pull:<provider>/<repository>#<number>" for a pull request, else "commit:<sha>" when there is a
   * commit, else "version:<project>@<version>" when both, else "".
   */
  changeKey: string;
  /** On a change thread's first message, once a second event joined: where the change has got to. */
  change?: FeedChange;
}

/** A change's stages; a later version may add more, drawn by their status. */
export type FeedChangeStage =
  | 'pending'
  | 'built'
  | 'scanned'
  | 'deployed'
  | 'rolled_back'
  | 'failed'
  | 'merged'
  | 'closed';

/** The badge of a change's thread (.scratch/feeds/design-stage-3.md, section 3). */
export interface FeedChange {
  stage: FeedChangeStage | string;
  status: FeedStatus; // the badge's colour
  event: string; // the event that decided it
  title: string; // that event's title
  at: string; // when it happened, RFC 3339
}

/** What a bot message carries beside an ordinary message's fields (section 5.4). */
export interface BotAuthor {
  name: string;
  /** null once the feed is deleted. */
  feedId: string | null;
}
