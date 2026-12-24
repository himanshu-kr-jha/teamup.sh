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
      Task: 'unit-tests · go-test',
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
    expect(viewOf({ ...tektonFailed, kind: 'pull' as never }).kind).toBe('plain');
    expect(viewOf({ ...tektonFailed, kind: 'pull' as never }).rows).toEqual([]);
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
