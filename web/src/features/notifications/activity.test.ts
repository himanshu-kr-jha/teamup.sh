import { describe, expect, it } from 'vitest';
import { ACTIVITY_TABS, PHONE_TABS, byDay, destination, detailOf, inTab, placeOf, saveTargetOf, tabOf, whereOf, type ActivityItem } from './activity';

const item = (type: string, data: Record<string, unknown> = {}, extra: Partial<ActivityItem> = {}): ActivityItem => ({
  id: `${type}-1`,
  type,
  title: 'A title',
  body: 'A body',
  data,
  readAt: null,
  createdAt: '2027-01-02T09:40:00Z',
  ...extra,
});

describe('the tabs of Activity', () => {
  it('are All, Mentions, Approvals and Feeds, in that order, then Saved', () => {
    expect(ACTIVITY_TABS.map((t) => t.label)).toEqual(['All', 'Mentions', 'Approvals', 'Feeds', 'Saved']);
    expect(ACTIVITY_TABS.map((t) => t.id)).toEqual(['all', 'mentions', 'approvals', 'feeds', 'saved']);
  });

  it.each([
    ['chat.mention', 'mentions'],
    ['task.mention', 'mentions'],
    ['code.mention', 'mentions'],
    // Somebody asks you to decide something.
    ['leave.asked', 'approvals'],
    ['access.requested', 'approvals'],
    ['password.reset_requested', 'approvals'],
    // Events from the tools the team uses.
    ['feed.alert', 'feeds'],
    ['code.checks_failed', 'feeds'],
    ['code.review_requested', 'feeds'],
    // Only under All.
    ['task.assigned', null],
    ['leave.decided', null],
    ['meeting.moved', null],
    ['drive.shared', null],
  ])('puts %s under %s', (type, tab) => {
    expect(tabOf(type)).toBe(tab);
  });

  it('on a phone are All, Mentions, Tasks, Calls and Feeds, as drawn, then Saved', () => {
    expect(PHONE_TABS.map((t) => t.label)).toEqual(['All', 'Mentions', 'Tasks', 'Calls', 'Feeds', 'Saved']);
  });

  it('puts tasks under Tasks and calls under Calls', () => {
    expect(inTab(item('task.assigned'), 'tasks')).toBe(true);
    expect(inTab(item('task.comment'), 'tasks')).toBe(true);
    expect(inTab(item('call.missed'), 'calls')).toBe(true);
    expect(inTab(item('recording.ready'), 'calls')).toBe(true);
    expect(inTab(item('chat.mention'), 'tasks')).toBe(false);
    expect(inTab(item('task.mention'), 'calls')).toBe(false);
  });

  it('shows everything under All and only its own under the others', () => {
    const mention = item('chat.mention');
    const assigned = item('task.assigned');
    expect(inTab(mention, 'all') && inTab(assigned, 'all')).toBe(true);
    expect(inTab(mention, 'mentions')).toBe(true);
    expect(inTab(assigned, 'mentions')).toBe(false);
    expect(inTab(item('leave.asked'), 'approvals')).toBe(true);
    expect(inTab(item('feed.alert'), 'feeds')).toBe(true);
  });
});

describe('where an item opens', () => {
  it.each<[string, Record<string, unknown>, ReturnType<typeof destination>]>([
    ['task.assigned', { taskId: 't1' }, { path: '/tasks/t1' }],
    ['chat.mention', { channelId: 'c1', messageId: 'm1' }, { path: '/chat/c1' }],
    // An approval opens today's leave requests page, to approve or decline there.
    ['leave.asked', { requestId: 'r1' }, { path: '/leave/requests' }],
    ['leave.decided', {}, { path: '/leave' }],
    ['leave.changed', {}, { path: '/leave' }],
    ['access.requested', {}, { path: '/projects' }],
    ['password.reset_requested', {}, { path: '/organization?tab=members' }],
    ['apikey.expiring', {}, { path: '/settings?tab=api-keys' }],
    ['meeting.moved', { startsAt: '2027-01-05T10:00:00' }, { path: '/meetings?date=2027-01-05' }],
    ['meeting.invited', {}, { path: '/meetings' }],
    ['call.knock', { callId: 'k1' }, { path: '/calls/k1' }],
    ['minutes.ready', { callId: 'k1' }, { path: '/calls/k1/minutes' }],
    ['recording.ready', { callId: 'k1' }, { path: '/meetings/calls?log=k1' }],
    ['feed.alert', { channelId: 'c1', messageId: 'm1', threadId: 'th' }, { path: '/chat/c1?message=m1' }],
    ['code.review', { url: 'https://github.com/x/y/pull/1' }, { url: 'https://github.com/x/y/pull/1' }],
    // Only a real web address is opened.
    ['code.review', { url: 'javascript:alert(1)' }, null],
    ['mail.domain_added', {}, null],
  ])('%s %j', (type, data, expected) => {
    expect(destination(item(type, data))).toEqual(expected);
  });
});

describe('the small line under an item', () => {
  it.each([
    ['chat.mention', 'Chat'],
    ['task.assigned', 'Tasks'],
    ['leave.asked', 'Leave'],
    ['feed.alert', 'Feed'],
    ['meeting.moved', 'Meetings'],
    ['call.knock', 'Calls'],
    ['drive.shared', 'Drive'],
    ['code.review', 'Code'],
    ['something.new', null],
  ])('names where %s came from: %s', (type, place) => {
    expect(placeOf(type)).toBe(place);
  });
});

describe('the days', () => {
  const now = new Date(2027, 0, 2, 12, 0);
  const at = (d: number, h: number) => new Date(2027, 0, d, h, 0).toISOString();

  it('groups newest first under Today, Yesterday and then the date', () => {
    const items = [item('a', {}, { id: '1', createdAt: at(2, 11) }), item('b', {}, { id: '2', createdAt: at(2, 9) }), item('c', {}, { id: '3', createdAt: at(1, 18) }), item('d', {}, { id: '4', createdAt: at(1 - 30, 8) })];
    const days = byDay(items, now);
    expect(days.map((d) => d.label)).toEqual(['Today', 'Yesterday', expect.stringMatching(/December/)]);
    expect(days[0].items.map((i) => i.id)).toEqual(['1', '2']);
    expect(days[2].items.map((i) => i.id)).toEqual(['4']);
  });

  it('has no days for no items', () => {
    expect(byDay([], now)).toEqual([]);
  });
});

describe('the lines under an item, as the Activity board prints them', () => {
  it('names the conversation of a thread reply and a reminder', () => {
    expect(whereOf(item('chat.thread_reply', { channelName: '# platform' }), true)).toBe('# platform');
    expect(whereOf(item('saved.reminder', { where: 'Tasks · Photon' }), true)).toBe('Tasks · Photon');
  });
  it('puts a missed call under Meetings on a computer and Calls on a phone', () => {
    expect(whereOf(item('call.missed'), true)).toBe('Meetings');
    expect(whereOf(item('call.missed'), false)).toBe('Calls');
  });
  it('says a leave request waits for you', () => {
    expect(whereOf(item('leave.asked'), true)).toBe('Needs your approval');
    expect(whereOf(item('leave.decided'), true)).toBe('Leave');
  });
  it('falls back to the part of TeamUp it came from', () => {
    expect(whereOf(item('task.assigned'), true)).toBe('Tasks');
  });
  it('writes a leave item as its dates and type', () => {
    const one = item('leave.asked', { startsOn: '2027-01-05', endsOn: '2027-01-07', typeName: 'Casual', part: 'full' });
    expect(detailOf(one)).toMatch(/Jan 5 - Jan 7 · Casual leave/);
    expect(detailOf(item('leave.asked', { startsOn: '2027-01-05', endsOn: '2027-01-05', typeName: 'Sick', part: 'full' }))).toMatch(/^Jan 5 · Sick leave$/);
    // Without the dates, the server's own words.
    expect(detailOf(item('leave.asked', {}))).toBe('A body');
    expect(detailOf(item('chat.mention'))).toBe('A body');
  });
});

describe('what swiping right saves', () => {
  it('is the message, the task or the file an item is about', () => {
    expect(saveTargetOf(item('chat.thread_reply', { channelId: 'c1', messageId: 'm1' }))).toEqual({ kind: 'message', itemId: 'm1', place: 'c1', label: 'A body' });
    expect(saveTargetOf(item('task.assigned', { taskId: 't1' }))).toEqual({ kind: 'task', itemId: 't1', label: 'A title' });
    expect(saveTargetOf(item('drive.shared', { itemId: 'f1', itemKind: 'file' }))).toEqual({ kind: 'file', itemId: 'f1', label: 'A title' });
  });
  it('is nothing for news with no one thing behind it', () => {
    expect(saveTargetOf(item('leave.asked', { leaveId: 'l1' }))).toBeNull();
    expect(saveTargetOf(item('drive.shared', { itemId: 'd1', itemKind: 'folder' }))).toBeNull();
  });
});

describe('where the new kinds open', () => {
  it('opens a reply in its conversation and a reminder where the saved thing is', () => {
    expect(destination(item('chat.thread_reply', { channelId: 'c1', messageId: 'm1' }))).toEqual({ path: '/chat/c1?message=m1' });
    expect(destination(item('saved.reminder', { kind: 'file', itemId: 'f1' }))).toEqual({ path: '/drive/f/f1' });
    expect(destination(item('saved.reminder', { kind: 'email', itemId: 'inbox/th1', mailboxId: 'b1' }))).toEqual({ path: '/mail/b1/inbox/th1' });
    expect(destination(item('saved.reminder', { kind: 'task', taskId: 't1', itemId: 't1' }))).toEqual({ path: '/tasks/t1' });
  });
  it('opens a missed call not from a conversation in the calls list', () => {
    expect(destination(item('call.missed', { callId: 'k1' }))).toEqual({ path: '/meetings/calls' });
  });
});
