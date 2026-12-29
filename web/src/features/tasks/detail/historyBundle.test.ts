import { describe, expect, it } from 'vitest';
import { bundleHistory, bundleSummary, type HistoryEvent } from './historyBundle';

const at = (minutes: number) => new Date(Date.UTC(2026, 11, 29, 9, 0) + minutes * 60_000).toISOString();
let n = 0;
const ev = (who: string, field: string, minutes: number, extra: Partial<HistoryEvent> = {}): HistoryEvent => ({
  id: `e${++n}`,
  userId: who,
  userName: who,
  field,
  oldValue: '',
  newValue: '',
  createdAt: at(minutes),
  ...extra,
});

const shape = (items: ReturnType<typeof bundleHistory>) =>
  items.map((i) => (i.kind === 'bundle' ? `${i.events[0].userId}x${i.events.length}` : i.event.field));

describe('bundling a run of changes', () => {
  it('puts consecutive changes by one person within a few minutes into one line', () => {
    const items = bundleHistory([
      ev('olivia', 'status', 0),
      ev('olivia', 'priority', 1),
      ev('olivia', 'priority', 3),
      ev('alice', 'status', 4),
    ]);
    expect(shape(items)).toEqual(['oliviax3', 'status']);
  });

  it('never folds away what the task is blocked on', () => {
    const items = bundleHistory([
      ev('olivia', 'priority', 0),
      ev('olivia', 'priority', 1),
      ev('olivia', 'status', 2),
      ev('olivia', 'blockedOn', 2),
    ]);
    expect(shape(items)).toEqual(['oliviax3', 'blockedOn']);
  });

  it('keeps changes apart when they are far apart in time', () => {
    expect(shape(bundleHistory([ev('olivia', 'status', 0), ev('olivia', 'priority', 60)]))).toEqual(['status', 'priority']);
  });

  it('keeps changes apart when somebody else came in between', () => {
    expect(shape(bundleHistory([ev('olivia', 'status', 0), ev('alice', 'status', 1), ev('olivia', 'priority', 2)]))).toEqual([
      'status',
      'status',
      'priority',
    ]);
  });

  it('never bundles the creation of the task', () => {
    expect(shape(bundleHistory([ev('olivia', 'created', 0), ev('olivia', 'status', 0), ev('olivia', 'priority', 1)]))).toEqual([
      'created',
      'oliviax2',
    ]);
  });

  it('tells GitHub moving a task for somebody from that person moving it', () => {
    const items = bundleHistory([ev('olivia', 'status', 0), ev('olivia', 'status', 1, { source: 'github' })]);
    expect(shape(items)).toEqual(['status', 'status']);
  });

  it('says what a bundle changed, each field once, with how many times', () => {
    const items = bundleHistory([
      ev('olivia', 'status', 0),
      ev('olivia', 'priority', 1),
      ev('olivia', 'status', 2),
      ev('olivia', 'dueDate', 3),
    ]);
    const bundle = items[0];
    expect(bundle.kind).toBe('bundle');
    if (bundle.kind !== 'bundle') return;
    expect(bundleSummary(bundle.events)).toBe('changed status twice, priority and the due date');
  });
});
