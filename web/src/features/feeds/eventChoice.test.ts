import { describe, expect, it } from 'vitest';
import {
  choiceOf,
  defaultEvents,
  eventCountLabel,
  groupsFor,
  selectGroup,
  toEvents,
  toggleEvent,
} from './eventChoice';
import type { CatalogueGroup } from './types';

const groups: CatalogueGroup[] = [
  {
    name: 'Builds',
    events: [
      { name: 'build.started', title: 'Build started', default: true },
      { name: 'build.running', title: 'Build running', default: false },
      { name: 'build.failed', title: 'Build failed', default: true },
    ],
  },
  { name: 'Deploys', events: [{ name: 'deploy.done', title: 'Deployed', default: true }] },
  { name: 'Other', events: [{ name: 'other', title: 'Any other event', default: true }] },
];

describe('choiceOf', () => {
  it('["*"] is Everything with every event checked', () => {
    const c = choiceOf(['*'], groups);
    expect(c.mode).toBe('all');
    expect([...c.selected].sort()).toEqual(['build.failed', 'build.running', 'build.started', 'deploy.done', 'other']);
  });

  it('a list is Choose with those events checked', () => {
    const c = choiceOf(['build.failed', 'other'], groups);
    expect(c.mode).toBe('choose');
    expect([...c.selected].sort()).toEqual(['build.failed', 'other']);
  });

  it('names the catalogue no longer has are dropped', () => {
    expect([...choiceOf(['build.failed', 'gone.event'], groups).selected]).toEqual(['build.failed']);
  });
});

describe('defaultEvents', () => {
  it('is every event chosen by default, other included', () => {
    expect(defaultEvents(groups)).toEqual(['build.started', 'build.failed', 'deploy.done', 'other']);
  });
});

describe('toEvents', () => {
  it('Everything is ["*"]', () => {
    expect(toEvents('all', new Set(), groups)).toEqual(['*']);
  });

  it('Choose gives the checked events in catalogue order', () => {
    expect(toEvents('choose', new Set(['other', 'build.failed', 'build.started']), groups)).toEqual([
      'build.started',
      'build.failed',
      'other',
    ]);
  });

  it('never an empty list: nothing checked under Choose is null', () => {
    expect(toEvents('choose', new Set(), groups)).toBeNull();
  });

  it('round trips', () => {
    const list = ['build.started', 'deploy.done'];
    const c = choiceOf(list, groups);
    expect(toEvents(c.mode, c.selected, groups)).toEqual(list);
    expect(toEvents(choiceOf(['*'], groups).mode, choiceOf(['*'], groups).selected, groups)).toEqual(['*']);
  });
});

describe('toggling', () => {
  it('toggleEvent adds and removes without touching the original', () => {
    const start = new Set(['build.failed']);
    const added = toggleEvent(start, 'other');
    expect([...added].sort()).toEqual(['build.failed', 'other']);
    expect([...start]).toEqual(['build.failed']);
    expect([...toggleEvent(added, 'other')]).toEqual(['build.failed']);
  });

  it('selectGroup checks every event of a group, or clears it when all are checked', () => {
    const builds = groups[0];
    const all = selectGroup(new Set(), builds);
    expect([...all].sort()).toEqual(['build.failed', 'build.running', 'build.started']);
    expect([...selectGroup(all, builds)]).toEqual([]);
  });
});

describe('eventCountLabel', () => {
  it('says Everything or how many', () => {
    expect(eventCountLabel(['*'])).toBe('Everything');
    expect(eventCountLabel(['a'])).toBe('1 event');
    expect(eventCountLabel(['a', 'b', 'c'])).toBe('3 events');
  });
});

describe('groupsFor', () => {
  const sourced: CatalogueGroup[] = [
    { ...groups[0], sources: ['webhook', 'gitlab', 'github', 'bitbucket'] },
    { ...groups[1], sources: ['webhook'] },
    { name: 'Code', sources: ['gitlab', 'github', 'bitbucket'], events: [{ name: 'pull.opened', title: 'Pull request opened', default: true }] },
    { ...groups[2], sources: ['webhook'] },
  ];
  it('offers the groups the source sends', () => {
    expect(groupsFor(sourced, 'webhook').map((g) => g.name)).toEqual(['Builds', 'Deploys', 'Other']);
    expect(groupsFor(sourced, 'github').map((g) => g.name)).toEqual(['Builds', 'Code']);
  });
  it('offers a group that does not say for every source', () => {
    expect(groupsFor(groups, 'gitlab')).toEqual(groups);
  });
});
