import { describe, expect, it } from 'vitest';
import { hiddenNews, isNewSince, newsFirst, newsLabel, type TaskNews } from './taskNews';

const news = (over: Partial<TaskNews>): TaskNews => ({
  taskId: 't1',
  count: 1,
  type: 'task.comment',
  fields: [],
  latestAt: '2026-12-30T10:00:00Z',
  since: '2026-12-30T10:00:00Z',
  ...over,
});

describe('what a card says about its news', () => {
  it('names who commented, by first name on the card and in full when read out', () => {
    const label = newsLabel(news({ actorName: 'Pat Lee' }));
    expect(label.short).toBe('Pat commented');
    expect(label.spoken).toBe('Updated since you last opened it: Pat Lee commented');
  });

  it('counts more than one, and says what came last', () => {
    expect(newsLabel(news({ count: 2, actorName: 'Pat' })).short).toBe('2 new · Pat commented');
    expect(newsLabel(news({ count: 3, actorName: 'Pat' })).spoken).toBe('3 updates since you last opened it, latest: Pat commented');
  });

  it('says each kind of news in words', () => {
    expect(newsLabel(news({ type: 'task.assigned', actorName: 'Pat Platform' })).short).toBe('Pat assigned you');
    expect(newsLabel(news({ type: 'task.assigned' })).short).toBe('Newly assigned to you');
    expect(newsLabel(news({ type: 'task.mention', actorName: 'Pat' })).short).toBe('Pat mentioned you');
    expect(newsLabel(news({ type: 'task.mention' })).short).toBe('Mentioned you');
    expect(newsLabel(news({ type: 'task.added', actorName: 'Sam' })).short).toBe('Sam added you');
    expect(newsLabel(news({ type: 'task.updated', fields: ['status'], status: 'in_review' })).short).toBe('Status: In Review');
    expect(newsLabel(news({ type: 'task.updated', fields: ['dueDate', 'status'], status: 'done' })).short).toBe('Status: Done');
    expect(newsLabel(news({ type: 'task.updated', fields: ['dueDate'] })).short).toBe('Due date changed');
    expect(newsLabel(news({ type: 'task.updated', fields: ['priority', 'title'], actorName: 'Pat' })).short).toBe('Pat updated it');
    expect(newsLabel(news({ type: 'code.checks_failed' })).short).toBe('Checks failed');
  });

  it('falls back to plain words for news from before names were recorded', () => {
    expect(newsLabel(news({})).short).toBe('New comment');
    expect(newsLabel(news({ type: 'task.updated' })).short).toBe('Updated');
    expect(newsLabel(news({ type: 'something.new' })).short).toBe('Updated');
  });
});

describe('the board with news', () => {
  it('puts cards with news first and keeps the rest in their order', () => {
    const cards = [{ id: 'a' }, { id: 'b' }, { id: 'c' }, { id: 'd' }];
    expect(newsFirst(cards, new Set(['c', 'b'])).map((c) => c.id)).toEqual(['b', 'c', 'a', 'd']);
  });

  it('counts the news the board does not hold', () => {
    expect(hiddenNews(3, { todo: 1, done: 0 })).toBe(2);
    expect(hiddenNews(1, { todo: 1 })).toBe(0);
    expect(hiddenNews(1, { todo: 2 }), 'never below none').toBe(0);
    expect(hiddenNews(2, undefined), 'not known yet').toBe(0);
  });
});

describe('new since you last looked', () => {
  const since = '2026-12-30T10:00:10Z';
  it('is what somebody else did from just before the earliest news on', () => {
    expect(isNewSince({ createdAt: '2026-12-30T10:00:09Z', userId: 'pat' }, since, 'me')).toBe(true);
    expect(isNewSince({ createdAt: '2026-12-30T10:05:00Z', userId: 'pat' }, since, 'me')).toBe(true);
    expect(isNewSince({ createdAt: '2026-12-30T09:59:00Z', userId: 'pat' }, since, 'me')).toBe(false);
  });
  it('is never what you did yourself, nor anything when there was no news', () => {
    expect(isNewSince({ createdAt: '2026-12-30T10:05:00Z', userId: 'me' }, since, 'me')).toBe(false);
    expect(isNewSince({ createdAt: '2026-12-30T10:05:00Z', userId: 'pat' }, null, 'me')).toBe(false);
  });
});
