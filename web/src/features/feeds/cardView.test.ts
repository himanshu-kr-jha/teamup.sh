import { describe, expect, it } from 'vitest';
import {
  cardTone,
  formatDuration,
  happenedAt,
  scanCounts,
  shortCommit,
  viewOf,
} from './cardView';
import type { FeedCardData, FeedStatus } from './types';

const base: FeedCardData = {
  v: 1,
  kind: 'plain',
  source: 'simple',
  event: 'something.happened',
  status: 'info',
  alert: false,
  title: 'Something happened',
  occurredAt: '2026-12-24T14:30:00Z',
  changeKey: '',
};

// Literals shaped like the backend's fixture cards (design sections 4.3, 4.4, 4.2).
const tektonFailed: FeedCardData = {
  ...base,
  kind: 'build',
  source: 'tekton',
  event: 'build.failed',
  status: 'failure',
  alert: true,
  title: 'build-and-push failed',
  text: 'Tasks Completed: 3 (Failed: 1, Cancelled 0), Skipped: 0',
  project: 'billing-api',
  commit: 'a1b2c3d4e5f6a7b8',
  branch: 'main',
  durationSeconds: 130,
  pipeline: { name: 'build-and-push', run: 'build-and-push-run-x7k2', task: 'unit-tests', step: 'go-test' },
  changeKey: 'commit:a1b2c3d4e5f6a7b8',
};

const harborScan: FeedCardData = {
  ...base,
  kind: 'image',
  source: 'harbor',
  event: 'scan.done',
  status: 'warning',
  title: 'Scan finished library/billing-api:1.4.2',
  image: { repository: 'library/billing-api', tag: '1.4.2', digest: 'sha256:0123456789abcdef0123456789abcdef' },
  scan: { severity: 'High', total: 7, fixable: 3, counts: { Low: 3, Critical: 1, High: 2, Medium: 1 }, scanner: 'Trivy' },
};

const deployDone: FeedCardData = {
  ...base,
  kind: 'deploy',
  event: 'deploy.done',
  status: 'success',
  title: 'Deployed 1.4.2 to production',
  project: 'billing-api',
  version: '1.4.2',
  previous: '1.4.1',
  environment: 'production',
  server: 'vm-3.example.com',
  durationSeconds: 130,
};

describe('cardTone', () => {
  const cases: [FeedStatus, string][] = [
    ['success', 'success'],
    ['failure', 'failure'],
    ['running', 'running'],
    ['pending', 'pending'],
    ['cancelled', 'cancelled'],
    ['info', 'info'],
    ['warning', 'warning'],
  ];
  it.each(cases)('status %s is tone %s', (status, tone) => {
    expect(cardTone({ ...base, status })).toBe(tone);
  });

  it('a rollback that is not a failure is violet, its colour of its own', () => {
    expect(cardTone({ ...deployDone, event: 'rollback.done', status: 'success' })).toBe('rollback');
    expect(cardTone({ ...deployDone, event: 'rollback.done', status: 'info' })).toBe('rollback');
  });

  it('a rollback that failed is red', () => {
    expect(cardTone({ ...deployDone, event: 'rollback.failed', status: 'failure' })).toBe('failure');
  });
});

describe('formatDuration', () => {
  it('reads seconds, minutes and hours', () => {
    expect(formatDuration(45)).toBe('45s');
    expect(formatDuration(130)).toBe('2m 10s');
    expect(formatDuration(120)).toBe('2m');
    expect(formatDuration(3780)).toBe('1h 3m');
    expect(formatDuration(3600)).toBe('1h');
    expect(formatDuration(0)).toBe('0s');
  });
});

describe('shortCommit', () => {
  it('is seven characters', () => {
    expect(shortCommit('a1b2c3d4e5f6a7b8')).toBe('a1b2c3d');
    expect(shortCommit('abc')).toBe('abc');
  });
});

describe('scanCounts', () => {
  it('lists counts from the worst severity down, skipping none', () => {
    expect(scanCounts({ Low: 3, Critical: 1, High: 2, Medium: 1, Unknown: 0 })).toBe('1 Critical, 2 High, 1 Medium, 3 Low');
  });
  it('keeps a severity this app does not know after the known ones', () => {
    expect(scanCounts({ Low: 1, Weird: 4 })).toBe('1 Low, 4 Weird');
  });
  it('is empty without counts', () => {
    expect(scanCounts(undefined)).toBe('');
    expect(scanCounts({})).toBe('');
  });
});

describe('viewOf rows', () => {
  const rowsOf = (card: FeedCardData) => Object.fromEntries(viewOf(card).rows.map((r) => [r.label, r.value]));

  it('build: pipeline and run, failing task and step, duration, branch, short commit', () => {
    const view = viewOf(tektonFailed);
    expect(view.kind).toBe('build');
    expect(view.tone).toBe('failure');
    expect(view.project).toBe('billing-api');
    expect(view.title).toBe('build-and-push failed');
    expect(rowsOf(tektonFailed)).toEqual({
      Pipeline: 'build-and-push · build-and-push-run-x7k2',
      'Failed at': 'unit-tests · go-test',
      Duration: '2m 10s',
      Branch: 'main',
      Commit: 'a1b2c3d',
    });
  });

  it('image: repository and tag, scan severity, the counts by severity, scanner', () => {
    // Two rows, not "High: 1 Critical, 2 High...", which reads as if High were a count.
    expect(rowsOf(harborScan)).toEqual({
      Image: 'library/billing-api:1.4.2',
      Severity: 'High',
      Found: '1 Critical, 2 High, 1 Medium, 3 Low',
      Fixable: '3 of 7',
      Scanner: 'Trivy',
    });
  });

  it('image: a digest stands in for a missing tag, shortened', () => {
    const card: FeedCardData = { ...harborScan, image: { repository: 'library/api', digest: harborScan.image!.digest }, scan: undefined };
    expect(rowsOf(card)).toEqual({ Image: 'library/api@sha256:0123456789ab' });
  });

  it('deploy: environment and server, previous to version, duration', () => {
    expect(rowsOf(deployDone)).toEqual({
      Environment: 'production · vm-3.example.com',
      Version: '1.4.1 to 1.4.2',
      Duration: '2m 10s',
    });
  });

  it('a rollback reads "back to"', () => {
    const card: FeedCardData = { ...deployDone, event: 'rollback.done', title: 'Rolled back to 1.4.1', version: '1.4.1', previous: '1.4.2' };
    expect(rowsOf(card).Version).toBe('1.4.2 back to 1.4.1');
    expect(viewOf(card).tone).toBe('rollback');
  });

  it('deploy with only a version shows just it', () => {
    expect(rowsOf({ ...deployDone, previous: undefined }).Version).toBe('1.4.2');
  });

  it('plain: title and text only', () => {
    const card: FeedCardData = { ...base, project: 'billing-api', text: 'hello', version: '9', branch: 'x' };
    const view = viewOf(card);
    expect(view.rows).toEqual([]);
    expect(view.text).toBe('hello');
    expect(view.title).toBe('Something happened');
  });

  it('an unknown kind, and an unknown version, render as plain', () => {
    expect(viewOf({ ...tektonFailed, kind: 'graph' as never }).kind).toBe('plain');
    expect(viewOf({ ...tektonFailed, kind: 'graph' as never }).rows).toEqual([]);
    expect(viewOf({ ...deployDone, v: 2 as never }).kind).toBe('plain');
  });

  it('carries the link only when it is http or https', () => {
    expect(viewOf({ ...base, url: 'https://harbor.example.com/x' }).url).toBe('https://harbor.example.com/x');
    expect(viewOf({ ...base, url: 'javascript:alert(1)' }).url).toBeUndefined();
  });

  it('does not say the project twice when the title is the project', () => {
    // A CloudEvent with no title falls back to its subject, often the project itself.
    const argo = viewOf({ ...base, source: 'cloudevents', title: 'billing-api', project: 'billing-api' });
    expect(argo.project).toBeUndefined();
    expect(argo.title).toBe('billing-api');
    expect(viewOf({ ...base, title: 'Applied 3 migrations', project: 'billing-api' }).project).toBe('billing-api');
  });

  it('has a label for the status badge', () => {
    expect(viewOf({ ...base, status: 'failure' }).statusLabel).toBe('Failed');
    expect(viewOf({ ...deployDone, event: 'rollback.done' }).statusLabel).toBe('Rolled back');
  });
});

describe('happenedAt', () => {
  const at = '2026-12-24T14:30:00Z';
  it('says nothing within a minute of the message', () => {
    expect(happenedAt({ ...base, occurredAt: at }, '2026-12-24T14:30:40Z')).toBeNull();
    expect(happenedAt({ ...base, occurredAt: at }, '2026-12-24T14:29:30Z')).toBeNull();
  });
  it('names the time when it is further from the message', () => {
    expect(happenedAt({ ...base, occurredAt: at }, '2026-12-24T14:35:00Z')).toMatch(/\d/);
  });
  it('says nothing for a time it cannot read', () => {
    expect(happenedAt({ ...base, occurredAt: 'nonsense' }, at)).toBeNull();
  });
});

// Stage 2: shaped like internal/integrations' and the GitLab reader's cards.
const pullOpened: FeedCardData = {
  ...base,
  kind: 'pull',
  source: 'github',
  event: 'pull.opened',
  status: 'running',
  title: '#12 Send invoice reminders',
  url: 'https://github.com/acme/billing-api/pull/12',
  project: 'billing-api',
  branch: 'bil-31-reminders',
  commit: '5f1d0e8c9b7a6f5e4d3c2b1a09f8e7d6c5b4a392',
  code: {
    provider: 'github',
    repository: 'acme/billing-api',
    number: 12,
    author: 'asha',
    head: 'bil-31-reminders',
    base: 'main',
    state: 'open',
    checks: 'pending',
    reviews: [
      { name: 'ravi', state: 'approved' },
      { name: 'meera', state: 'requested' },
      { name: 'arun', state: 'changes_requested' },
    ],
  },
  changeKey: 'pull:github/acme/billing-api#12',
};

describe('a pull request card', () => {
  it('has its repository, branches, author, reviews and checks', () => {
    expect(viewOf(pullOpened).rows).toEqual([
      { label: 'Repository', value: 'acme/billing-api' },
      { label: 'Branches', value: 'bil-31-reminders → main' },
      { label: 'Author', value: 'asha' },
      { label: 'Reviews', value: 'ravi approved, arun asked for changes, meera to review' },
      { label: 'Checks', value: 'Running' },
    ]);
    expect(viewOf(pullOpened).kind).toBe('pull');
  });

  it('says on its badge what happened', () => {
    const label = (event: string, state = 'open') =>
      viewOf({ ...pullOpened, event, code: { ...pullOpened.code, state } }).statusLabel;
    expect(label('pull.opened')).toBe('Open');
    expect(label('pull.opened', 'draft')).toBe('Draft');
    expect(label('pull.ready')).toBe('Ready');
    expect(label('pull.reopened')).toBe('Open');
    expect(label('pull.review_requested')).toBe('Review asked');
    expect(label('pull.approved')).toBe('Approved');
    expect(label('pull.changes_requested')).toBe('Changes asked');
    expect(label('pull.reviewed')).toBe('Reviewed');
    expect(label('pull.updated')).toBe('Updated');
    expect(label('pull.merged', 'merged')).toBe('Merged');
    expect(label('pull.closed', 'closed')).toBe('Closed');
  });

  it('names who did it, and the merge commit once merged', () => {
    const merged = viewOf({
      ...pullOpened,
      event: 'pull.merged',
      status: 'success',
      code: { ...pullOpened.code, state: 'merged', actor: 'ravi', checks: 'passing', mergeCommit: 'a9b8c7d6e5f4a3b2' },
    });
    expect(merged.rows).toContainEqual({ label: 'Merged by', value: 'ravi' });
    expect(merged.rows).toContainEqual({ label: 'Commit', value: 'a9b8c7d' });
    expect(merged.rows).toContainEqual({ label: 'Checks', value: 'Passed' });
    const asked = viewOf({ ...pullOpened, event: 'pull.review_requested', code: { ...pullOpened.code, actor: 'meera' } });
    expect(asked.rows).toContainEqual({ label: 'Reviewer', value: 'meera' });
  });
});

describe('a push card', () => {
  it('has the repository, branch, commit and how many commits', () => {
    const push = viewOf({
      ...base,
      kind: 'push',
      source: 'gitlab',
      event: 'push.done',
      title: 'Pushed 2 commits to main',
      branch: 'main',
      commit: 'a9b8c7d6e5f4a3b2c1d0',
      code: { provider: 'gitlab', repository: 'acme/billing-api', author: 'Ravi Kumar', commits: 2 },
    });
    expect(push.kind).toBe('push');
    expect(push.statusLabel).toBe('Pushed');
    expect(push.rows).toEqual([
      { label: 'Repository', value: 'acme/billing-api' },
      { label: 'Branch', value: 'main' },
      { label: 'Commit', value: 'a9b8c7d' },
      { label: 'Pushed by', value: 'Ravi Kumar' },
    ]);
  });
});

describe('richer build and image cards', () => {
  it('a build for a pull request names it, and where it failed', () => {
    const ci = viewOf({
      ...tektonFailed,
      source: 'gitlab',
      code: { provider: 'gitlab', repository: 'acme/billing-api', number: 12, checks: 'failing' },
    });
    expect(ci.rows).toContainEqual({ label: 'Pull request', value: 'acme/billing-api #12' });
    expect(ci.rows).toContainEqual({ label: 'Failed at', value: 'unit-tests · go-test' });
    expect(viewOf(tektonFailed).rows).toContainEqual({ label: 'Failed at', value: 'unit-tests · go-test' });
    expect(viewOf({ ...tektonFailed, status: 'success' }).rows).toContainEqual({ label: 'Task', value: 'unit-tests · go-test' });
  });

  it('a build of a commit names its repository', () => {
    const ci = viewOf({ ...tektonFailed, source: 'github', code: { provider: 'github', repository: 'acme/web' } });
    expect(ci.rows).toContainEqual({ label: 'Repository', value: 'acme/web' });
  });

  it('a scan says how many can be fixed, and a replication where it copied from and to', () => {
    const scan = viewOf({
      ...base,
      kind: 'image',
      image: { repository: 'library/billing-api', tag: '1.4.2' },
      scan: { severity: 'High', total: 9, fixable: 4, counts: { High: 2, Low: 7 } },
    });
    expect(scan.rows).toContainEqual({ label: 'Fixable', value: '4 of 9' });
    const replicated = viewOf({
      ...base,
      kind: 'image',
      event: 'replication.done',
      image: { repository: 'billing-api', tag: '1.4.2' },
      replication: {
        trigger: 'EVENT_BASED',
        source: 'harbor.example.com/library',
        destination: 'harbor-dr.example.com/mirror',
        succeeded: 2,
        failed: 1,
      },
    });
    expect(replicated.rows).toEqual([
      { label: 'Image', value: 'billing-api:1.4.2' },
      { label: 'From', value: 'harbor.example.com/library' },
      { label: 'To', value: 'harbor-dr.example.com/mirror' },
      { label: 'Artifacts', value: '2 copied, 1 failed' },
    ]);
    expect(viewOf({ ...base, kind: 'image', text: '2 copied', replication: { succeeded: 2 } }).text).toBeUndefined();
    expect(viewOf({ ...base, kind: 'image', text: 'Copied by hand', replication: { succeeded: 2 } }).text).toBe('Copied by hand');
  });
});

describe('a change thread’s first message', () => {
  const pull: FeedCardData = {
    ...base,
    kind: 'pull',
    source: 'github',
    event: 'pull.opened',
    status: 'running',
    title: '#12 Faster invoices',
    code: { provider: 'github', repository: 'acme/billing-api', number: 12 },
  };
  const at = '2026-12-25T10:05:00Z';
  const changed = (stage: string, status: FeedStatus, title = 'x', event = 'build.done'): FeedCardData => ({
    ...pull,
    change: { stage, status, event, title, at },
  });

  it('keeps its own badge until the change moves', () => {
    const view = viewOf(pull);
    expect(view.statusLabel).toBe('Open');
    expect(view.latest).toBeUndefined();
  });

  it.each([
    ['pending', 'pending', 'Pending', 'pending'],
    ['built', 'success', 'Built', 'success'],
    ['scanned', 'success', 'Scanned', 'success'],
    ['scanned', 'warning', 'Scanned', 'warning'],
    ['deployed', 'success', 'Deployed', 'success'],
    ['rolled_back', 'success', 'Rolled back', 'rollback'],
    ['failed', 'failure', 'Failed', 'failure'],
    ['merged', 'success', 'Merged', 'success'],
    ['closed', 'cancelled', 'Closed', 'cancelled'],
  ] as const)('shows the change at %s (%s) as %s', (stage, status, label, tone) => {
    const view = viewOf(changed(stage, status));
    expect(view.statusLabel).toBe(label);
    expect(view.tone).toBe(tone);
  });

  it('says which event decided it, unless that is itself', () => {
    expect(viewOf(changed('failed', 'failure', 'build-and-push failed', 'build.failed')).latest).toBe(
      'build-and-push failed'
    );
    expect(viewOf(changed('merged', 'success', '#12 Faster invoices', 'pull.opened')).latest).toBeUndefined();
  });

  it('reads a stage a later version adds by its colour', () => {
    const view = viewOf(changed('verified', 'success'));
    expect(view.statusLabel).toBe('Succeeded');
    expect(view.tone).toBe('success');
  });
});
